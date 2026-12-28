package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const crmDir = "plugins/acme/crm/1.0.0/"

// pngOf is a real PNG of the given sides; noisy: random-looking pixels that do not compress, for the size limits.
func pngOf(t *testing.T, w, h int, noisy bool) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	x := uint32(1)
	for i := range img.Pix {
		img.Pix[i] = 0xff
		if noisy {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			img.Pix[i] = byte(x)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Real WebP pictures of one colour, 640x400 (the standard library writes no WebP): lossless, and the extended format with metadata and animated.
var (
	webpPlain    = unb64("UklGRi4AAABXRUJQVlA4TCEAAAAvf8JjAAdQnqJUq/8BAEX6/58i+p/63//+97///e//ggAA")
	webpExtended = unb64("UklGRlYAAABXRUJQVlA4WAoAAAAIAAAAfwIAjwEAVlA4TCEAAAAvf8JjAAdQnqJUq/8BAEX6/58i+p/63//+97///e//ggAARVhJRg4AAABJSSoACAAAAAAAAAAAAA==")
	webpAnimated = unb64("UklGRoYAAABXRUJQVlA4WAoAAAACAAAAfwIAjwEAQU5JTQYAAAAAAAAAAABBTk1GKgAAAAAAAAAAAH8CAI8BAGQAAAJWUDhMEQAAAC9/wmMAB1CeolSr/4GI6H8AAEFOTUYoAAAAAAAAAAAAfwIAjwEAZAAAAFZQOEwPAAAAL3/CYwAHENWK/gciov8BAA==")
)

func unb64(s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// lossyWebP is the smallest lossy WebP container the check reads: a key frame header with the given sides.
func lossyWebP(w, h int) string {
	frame := []byte{0x10, 0, 0, 0x9d, 0x01, 0x2a, byte(w), byte(w >> 8), byte(h), byte(h >> 8)}
	out := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 \x0a\x00\x00\x00"), frame...)
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return string(out)
}

// card answers for acme/crm with this icon and these screens in its listing.
func card(icon string, screens ...string) string {
	s := strings.Replace(goodAnswer, "listing/icon.png", icon, 1)
	var list []string
	for _, f := range screens {
		list = append(list, `{"file": "`+f+`", "alt": "The board", "w": 800, "h": 500}`)
	}
	return strings.Replace(s, `{"file": "listing/screens/a.png", "alt": "The board", "w": 800, "h": 500}`, strings.Join(list, ", "), 1)
}

func TestCardPicturesPass(t *testing.T) {
	icon, shot := pngOf(t, 256, 256, false), pngOf(t, 800, 500, false)
	cases := map[string]struct {
		answer string
		files  map[string]string
	}{
		"png": {goodAnswer, map[string]string{"listing/icon.png": icon, "listing/screens/a.png": shot}},
		"webp": {card("listing/icon.png", "listing/screens/a.webp", "listing/screens/b.webp", "listing/screens/c.webp"), map[string]string{
			"listing/icon.png": icon, "listing/screens/a.webp": webpPlain, "listing/screens/b.webp": webpExtended, "listing/screens/c.webp": lossyWebP(800, 500)}},
		"six screens": {card("listing/icon.png", "listing/screens/1.png", "listing/screens/2.png", "listing/screens/3.png", "listing/screens/4.png", "listing/screens/5.png", "listing/screens/6.png"), map[string]string{
			"listing/icon.png": icon, "listing/screens/1.png": shot, "listing/screens/2.png": shot, "listing/screens/3.png": shot, "listing/screens/4.png": shot, "listing/screens/5.png": shot, "listing/screens/6.png": shot}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := run(t, withFiles(t, c.files), fakeHarnsy(t, c.answer)); len(got) != 0 {
				t.Fatalf("unexpected problems:\n%s", strings.Join(got, "\n"))
			}
		})
	}
}

// A screenshot may be larger than a text file may be.
func TestScreenOverTheTextLimitPasses(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 800, 500))
	x := uint32(7)
	for i := range img.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = byte(x)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if b.Len() <= maxFile || b.Len() > maxScreenBytes {
		t.Fatalf("the fixture is %d bytes, want between %d and %d", b.Len(), maxFile, maxScreenBytes)
	}
	if got := run(t, withFiles(t, map[string]string{"listing/screens/a.png": b.String()}), fakeHarnsy(t, goodAnswer)); len(got) != 0 {
		t.Fatalf("unexpected problems:\n%s", strings.Join(got, "\n"))
	}
}

func withFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	return catalog(t, func(w func(string, string)) {
		for f, data := range files {
			w(crmDir+f, data)
		}
	})
}

func TestCardPicturesRefused(t *testing.T) {
	icon, shot := pngOf(t, 256, 256, false), pngOf(t, 800, 500, false)
	var jpg, gf bytes.Buffer
	src := image.NewPaletted(image.Rect(0, 0, 800, 500), color.Palette{color.Black, color.White})
	if err := jpeg.Encode(&jpg, src, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gf, src, nil); err != nil {
		t.Fatal(err)
	}
	svg := `<svg xmlns="https://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	flip := []byte(shot)
	flip[len(flip)/2] ^= 0xff
	bomb := []byte(shot)
	binary.BigEndian.PutUint32(bomb[16:], 100000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29])) // a true header: only the sides give it away
	grownWebP := []byte(webpExtended)                                      // the frame inside is still 640x400
	grownWebP[24]++
	cases := map[string]struct{ file, data, want string }{
		"svg as png":            {"listing/icon.png", svg, "not a PNG"},
		"svg":                   {"listing/icon.svg", svg, "not a place"},
		"jpeg as png":           {"listing/screens/a.png", jpg.String(), "not a PNG"},
		"jpeg":                  {"listing/screens/a.jpg", jpg.String(), "not a place"},
		"gif as webp":           {"listing/screens/a.webp", gf.String(), "not a WebP"},
		"png as webp":           {"listing/screens/a.webp", shot, "not a WebP"},
		"webp as png":           {"listing/screens/a.png", webpPlain, "not a PNG"},
		"text as png":           {"listing/icon.png", "just words\n", "not a PNG"},
		"empty":                 {"listing/icon.png", "", "not a PNG"},
		"signature only":        {"listing/icon.png", shot[:8], "not a PNG"},
		"png cut short":         {"listing/screens/a.png", shot[:len(shot)-20], "not a PNG"},
		"png with a bad byte":   {"listing/screens/a.png", string(flip), "not a PNG"},
		"png with a tail":       {"listing/screens/a.png", shot + "PK\x03\x04zip", "after the end"},
		"png that claims a lot": {"listing/screens/a.png", string(bomb), "100000x500: at most 2560x1600"},
		"webp cut short":        {"listing/screens/a.webp", webpPlain[:len(webpPlain)-6], "not a WebP"},
		"webp with a tail":      {"listing/screens/a.webp", webpPlain + "PK\x03\x04zip", "not a WebP"},
		"webp, two sizes":       {"listing/screens/a.webp", string(grownWebP), "not a WebP"},
		"webp animated":         {"listing/screens/a.webp", webpAnimated, "animated"},
		"icon not square":       {"listing/icon.png", shot, "square"},
		"icon too wide":         {"listing/icon.png", pngOf(t, 1025, 1025, false), "at most 1024x1024"},
		"icon too heavy":        {"listing/icon.png", pngOf(t, 256, 256, true), "bytes, at most 102400"},
		"screen too heavy":      {"listing/screens/a.png", pngOf(t, 800, 500, true), "bytes, at most 819200"},
		"screen too small":      {"listing/screens/a.png", icon, "at least 640x400"},
		"screen too wide":       {"listing/screens/a.png", pngOf(t, 2561, 500, false), "at most 2560x1600"},
		"key in a picture":      {"listing/screens/a.png", withText(shot, "ghp_"+strings.Repeat("a", 36)), "key or token"},
		"beside the icon":       {"listing/other.png", icon, "not a place"},
		"in docs":               {"listing/docs/a.png", shot, "not a place"},
		"deeper":                {"listing/screens/x/a.png", shot, "not a place"},
		"upper case":            {"listing/screens/A.PNG", shot, "not a place"},
		"in lua":                {"lua/a.png", shot, "not UTF-8"},
		"in web":                {"web/a.png", shot, "not UTF-8"},
		"at the top":            {"icon.png", icon, "not UTF-8"},
		"no picture name":       {"listing/screens/a.bin", shot, "not UTF-8"},
		"not in the card":       {"listing/screens/extra.png", shot, "does not name it"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			answer := goodAnswer
			if strings.HasSuffix(c.file, "a.webp") {
				answer = card("listing/icon.png", "listing/screens/a.webp")
			}
			got := run(t, withFiles(t, map[string]string{c.file: c.data}), fakeHarnsy(t, answer))
			want(t, got, c.want)
			want(t, got, crmDir+c.file)
		})
	}
}

// withText puts a tEXt chunk with the text right after the PNG's header chunk.
func withText(pic, text string) string {
	img := []byte(pic)
	const head = 8 + 25 // signature, IHDR
	return string(img[:head]) + pngChunk("tEXt", "Comment\x00"+text) + string(img[head:])
}

func pngChunk(typ, data string) string {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ + data)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE([]byte(typ+data)))
	return b.String()
}

func TestPicturesCountedWithoutHarnsy(t *testing.T) {
	shot := pngOf(t, 640, 400, false)
	files := map[string]string{"listing/icon.png": pngOf(t, 64, 64, false), "listing/icon.webp": webpPlain}
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		files["listing/screens/"+n+".png"] = shot
	}
	var p problems
	var notes []string
	checkTree(&p, &notes, withFiles(t, files), options{}, nil, account{})
	want(t, p.list, "2 icons")
	want(t, p.list, "7 screenshots")
}

// A picture under a name of a place is still refused when it is a link.
func TestPictureLinkRefused(t *testing.T) {
	dir := catalog(t, nil)
	f := filepath.Join(dir, crmDir, "listing/icon.png")
	if err := os.Symlink("/etc/passwd", f); err != nil {
		t.Fatal(err)
	}
	want(t, run(t, dir, fakeHarnsy(t, goodAnswer)), "symbolic link")
}
