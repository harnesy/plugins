package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"path"
	"regexp"
	"strings"
)

// The card's pictures are the only files of a version that are not text. A picture is judged by its bytes, never by its name; the limits
// are the ones of harnsy's own check (/docs/plugin-v1.md, «listing») and of CONTRIBUTING.md.
const (
	maxScreenBytes = 800 << 10
	maxScreens     = 6
)

// pictureRule is what a picture of one place must be.
type pictureRule struct {
	maxBytes               int
	minW, minH, maxW, maxH int
	square                 bool
}

var (
	iconRule   = pictureRule{maxBytes: maxIconBytes, maxW: maxIconPx, maxH: maxIconPx, square: true}
	screenRule = pictureRule{maxBytes: maxScreenBytes, minW: 640, minH: 400, maxW: 2560, maxH: 1600}

	iconRE       = regexp.MustCompile(`^listing/icon\.(png|webp)$`)
	screenRE     = regexp.MustCompile(`^listing/screens/[a-z0-9][a-z0-9._-]{0,63}\.(png|webp)$`)
	pictureExtRE = regexp.MustCompile(`(?i)\.(png|apng|webp|jpe?g|gif|svgz?|avif|bmp|ico|tiff?)$`)
)

const picturePlaces = "listing/icon.png (or .webp) and listing/screens/<name>.png (or .webp), names in lowercase"

// isCardPicture: a file under listing/ that is named as a picture. Everything else is checked as text.
func isCardPicture(in string) bool {
	return strings.HasPrefix(in, "listing/") && pictureExtRE.MatchString(in)
}

// checkPicture checks one picture of the card: its place, its size, that its bytes are the PNG or WebP its name says and nothing more, and its sides.
func checkPicture(p *problems, fr, in string, b []byte) {
	var rule pictureRule
	switch {
	case iconRE.MatchString(in):
		rule = iconRule
	case screenRE.MatchString(in):
		rule = screenRule
	default:
		p.add(fr, "not a place for a picture — the card's pictures are PNG or WebP: %s", picturePlaces)
		return
	}
	if len(b) > rule.maxBytes {
		p.add(fr, "%d bytes, at most %d", len(b), rule.maxBytes)
		return
	}
	if secretRE.Match(b) {
		p.add(fr, "looks like a key or token inside the picture's data — remove it; never put secrets in a plugin")
	}
	kind, read := "PNG", readPNG
	if path.Ext(in) == ".webp" {
		kind, read = "WebP", readWebP
	}
	w, h, err := read(b, rule)
	switch {
	case errors.Is(err, errSides):
		p.add(fr, "%dx%d: at most %dx%d", w, h, rule.maxW, rule.maxH)
	case err != nil:
		p.add(fr, "not a %s picture by its content (%v) — save it again as a real %s", kind, err, kind)
	case w < rule.minW || h < rule.minH:
		p.add(fr, "%dx%d: at least %dx%d", w, h, rule.minW, rule.minH)
	case rule.square && w != h:
		p.add(fr, "%dx%d: the icon is a square picture", w, h)
	}
}

// checkPictureSet: at most one icon and maxScreens screenshots, and the card names each of them (card: harnsy ran and gave the listing).
func checkPictureSet(p *problems, rel string, pictures []string, l *listing) {
	icons, screens := 0, 0
	for _, in := range pictures {
		if iconRE.MatchString(in) {
			icons++
		} else if screenRE.MatchString(in) {
			screens++
		}
	}
	if icons > 1 {
		p.add(rel, "%d icons under listing/, at most 1", icons)
	}
	if screens > maxScreens {
		p.add(rel, "%d screenshots under listing/screens/, at most %d", screens, maxScreens)
	}
	if l == nil {
		return
	}
	named := map[string]bool{}
	if l.Icon != nil {
		named[l.Icon.File] = true
	}
	for _, s := range l.Screens {
		named[s.File] = true
	}
	for _, in := range pictures {
		if !named[in] {
			p.add(rel+"/"+in, "the card does not name it — name it in `listing` (icon or screens) of plugin.yaml, or leave the file out")
		}
	}
}

var (
	errSides = errors.New("too large")
	errTail  = errors.New("data after the end of the picture")
)

// tooLarge is asked before anything is decoded: a few bytes may claim a huge picture.
func (r pictureRule) tooLarge(w, h int) bool { return w > r.maxW || h > r.maxH }

// readPNG decodes the whole picture and refuses bytes after its last chunk (a second file hidden behind the picture).
func readPNG(b []byte, rule pictureRule) (w, h int, err error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0, err
	}
	w, h = cfg.Width, cfg.Height
	if rule.tooLarge(w, h) {
		return w, h, errSides
	}
	r := bytes.NewReader(b)
	if _, err := png.Decode(r); err != nil {
		return w, h, err
	}
	if r.Len() > 0 {
		return w, h, errTail
	}
	return w, h, nil
}

// readWebP reads the container: the length it names is the file's own, its chunks fill it exactly, one still frame, whose sides are the canvas's. The
// standard library has no WebP decoder; the pixels are decoded by `harnsy plugin check`, which reads every picture the card names.
func readWebP(b []byte, rule pictureRule) (w, h int, err error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, errors.New("no WebP header")
	}
	if uint64(binary.LittleEndian.Uint32(b[4:]))+8 != uint64(len(b)) {
		return 0, 0, errors.New("its header names another length")
	}
	canvasW, canvasH, frames := 0, 0, 0
	for rest, first := b[12:], true; len(rest) > 0; first = false {
		if len(rest) < 8 {
			return 0, 0, errors.New("a chunk is cut short")
		}
		id, size := string(rest[:4]), uint64(binary.LittleEndian.Uint32(rest[4:]))
		padded := size + size%2
		if padded > uint64(len(rest)-8) {
			return 0, 0, errors.New("a chunk is cut short")
		}
		data := rest[8 : 8+size]
		rest = rest[8+padded:]
		if first && id != "VP8 " && id != "VP8L" && id != "VP8X" {
			return 0, 0, fmt.Errorf("it starts with a chunk %q", id)
		}
		switch id {
		case "VP8X":
			if !first || len(data) != 10 {
				return 0, 0, errors.New("a broken VP8X chunk")
			}
			canvasW, canvasH = 1+uint24(data[4:]), 1+uint24(data[7:])
		case "ANIM", "ANMF":
			return 0, 0, errors.New("animated; the card takes still pictures")
		case "VP8 ": // RFC 6386 9.1: a key frame, its start code, two 14-bit sides
			if len(data) < 10 || data[0]&1 != 0 || !bytes.Equal(data[3:6], []byte{0x9d, 0x01, 0x2a}) {
				return 0, 0, errors.New("a broken VP8 frame")
			}
			w, h = int(binary.LittleEndian.Uint16(data[6:])&0x3fff), int(binary.LittleEndian.Uint16(data[8:])&0x3fff)
			frames++
		case "VP8L": // a signature byte, two 14-bit sides minus one, alpha bit, version 0
			if len(data) < 5 || data[0] != 0x2f || data[4]>>5 != 0 {
				return 0, 0, errors.New("a broken VP8L frame")
			}
			v := binary.LittleEndian.Uint32(data[1:])
			w, h = 1+int(v&0x3fff), 1+int(v>>14&0x3fff)
			frames++
		}
	}
	switch {
	case frames != 1:
		return 0, 0, fmt.Errorf("%d frames, want one", frames)
	case canvasW != 0 && (canvasW != w || canvasH != h):
		return 0, 0, errors.New("the frame and the canvas have different sides")
	case w == 0 || h == 0:
		return 0, 0, errors.New("a side of 0")
	case rule.tooLarge(w, h):
		return w, h, errSides
	}
	return w, h, nil
}

func uint24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
