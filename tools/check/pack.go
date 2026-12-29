package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Solution Packs: packs/<publisher>/<name>/<version>/, a folder with pack.yaml (harnsy's /docs/pack-v1.md). What a pack may be and say is
// harnsy's to judge (`harnsy bundle check --json`, harnsy 0.12 or newer); here are the rules of the repository and of the signer.

const (
	packPublisher = "harnsy" // the only publisher of packs for now
	maxPackFiles  = 126      // harnsy's 128 entries less manifest.json and the signature
	maxPackYAML   = 256 << 10
)

// packNameRE and deviceRE are the signer's rule for a file's name: one name is one file on every computer.
var (
	packNameRE = regexp.MustCompile(`^` + packPart + `(/` + packPart + `)*$`)
	deviceRE   = regexp.MustCompile(`(?i)(^|/)(con|prn|aux|nul|com[1-9]|lpt[1-9]) *(\.|/|$)`)
)

const packPart = `[A-Za-z0-9_@+-]([A-Za-z0-9._@+ -]*[A-Za-z0-9_@+-])?`

// packResult is what `harnsy bundle check --json` says about one folder.
type packResult struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string   `json:"code"`
		Message string   `json:"message"`
		Lines   []string `json:"lines"`
	} `json:"error"`
	Kind           string   `json:"kind"`
	ID             string   `json:"id"`
	Version        string   `json:"version"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	Warnings       []string `json:"warnings"`
}

// checkPack checks one packs/<publisher>/<name>/<version>/ folder and, with a harnsy, asks its own check and builds the file.
func checkPack(p *problems, notes *[]string, dir, v string, opt options, run bool) {
	rel, _ := filepath.Rel(dir, v)
	rel = filepath.ToSlash(rel)
	parts := strings.Split(rel, "/")
	pub, name, ver := parts[1], parts[2], parts[3]
	if !partRE.MatchString(pub) || !partRE.MatchString(name) || !semverRE.MatchString(ver) {
		p.add(rel, "want packs/<publisher>/<name>/<MAJOR.MINOR.PATCH> in lowercase letters, digits and dashes")
		return
	}
	if pub != packPublisher {
		p.add(rel, "packs are taken from the publisher `%s` only for now", packPublisher)
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "publishers", pub+".json")); err != nil {
		p.add(rel, "no publishers/%s.json", pub)
	}
	checkPackFiles(p, notes, v, rel)
	switch {
	case !run:
	case opt.harnsy == "":
		*notes = append(*notes, rel+": harnsy not given (--harnsy), so `bundle check` and `bundle build` were not run")
	default:
		abs, _ := filepath.Abs(v)
		runPackCheck(p, notes, rel, abs, pub, name, ver, opt.harnsy)
	}
}

func checkPackFiles(p *problems, notes *[]string, v, rel string) {
	var total int64
	n := 0
	spec := false
	filepath.WalkDir(v, func(f string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		in, _ := filepath.Rel(v, f)
		in = filepath.ToSlash(in)
		fr := rel + "/" + in
		if !d.Type().IsRegular() {
			p.add(fr, "not a plain file (a symbolic link?) — commit the file itself")
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		n++
		total += info.Size()
		if !packNameRE.MatchString(in) || deviceRE.MatchString(in) {
			p.add(fr, "the signer refuses this name — Latin letters, digits, `_@+-`, a dot or a space inside a name, and no device name of Windows")
		}
		if in == "manifest.json" || strings.HasPrefix(in, "signatures/") {
			p.add(fr, "written when the pack is built and signed — leave it out")
		}
		if in == "pack.yaml" {
			spec = true
			if info.Size() > maxPackYAML {
				p.add(fr, "%d bytes, at most %d", info.Size(), maxPackYAML)
			}
		}
		if info.Size() > maxVersion {
			return nil // counted in the total below
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		switch {
		case bytes.HasPrefix(b, []byte("PK\x03\x04")):
			*notes = append(*notes, fr+": a built bundle inside the pack — the security review reads what is in it")
		case utf8.Valid(b) && bytes.IndexByte(b, 0) < 0:
			scanText(p, fr, string(b))
		case secretRE.Match(b):
			p.add(fr, "looks like a key or token inside the file's data — remove it")
		}
		return nil
	})
	if !spec {
		p.add(rel+"/pack.yaml", "missing — a pack is a folder with pack.yaml")
	}
	if total > maxVersion {
		p.add(rel, "%d bytes in all, at most %d", total, maxVersion)
	}
	if n > maxPackFiles {
		p.add(rel, "%d files, at most %d", n, maxPackFiles)
	}
}

func runPackCheck(p *problems, notes *[]string, rel, abs, pub, name, ver, harnsy string) {
	out, err := exec.Command(harnsy, "bundle", "check", abs, "--json", "--publisher", pub).Output()
	var res packResult
	if json.Unmarshal(out, &res) != nil {
		msg := "no JSON answer"
		if err != nil {
			msg = err.Error()
		}
		p.add(rel, "`harnsy bundle check --json` gave no answer (%s) — it needs harnsy 0.12 or newer, and 0.12.0-rc.3 is too early (tools/harnsy-version)", msg)
		return
	}
	if !res.OK {
		p.add(rel, "harnsy bundle check refuses it: %s %s", res.Error.Code, oneLineMsg(strings.Join(append([]string{res.Error.Message}, res.Error.Lines...), "; ")))
		return
	}
	if res.Kind != "pack" {
		p.add(rel, "harnsy bundle check says it is a bundle of kind %q, not a pack", res.Kind)
	}
	if res.ID != pub+"/"+name || res.Version != ver {
		p.add(rel, "pack.yaml says %s %s but the path says %s/%s %s", res.ID, res.Version, pub, name, ver)
	}
	for _, w := range res.Warnings {
		*notes = append(*notes, rel+": "+w)
	}
	tmp, err := os.MkdirTemp("", "packcheck")
	if err != nil {
		p.add(rel, "%v", err)
		return
	}
	defer os.RemoveAll(tmp)
	if o, err := exec.Command(harnsy, "bundle", "build", abs, "--publisher", pub, "-o", filepath.Join(tmp, "x.harnsy")).CombinedOutput(); err != nil {
		p.add(rel, "harnsy bundle build refuses it: %s", oneLineMsg(string(o)))
		return
	}
	*notes = append(*notes, rel+": manifest_sha256 "+res.ManifestSHA256)
}

// versionFolders are the version folders under plugins/ or packs/, by «<publisher>/<name>».
func versionFolders(dir, root string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	vers, _ := filepath.Glob(filepath.Join(dir, root, "*", "*", "*"))
	for _, v := range vers {
		if st, err := os.Stat(v); err != nil || !st.IsDir() || !semverRE.MatchString(filepath.Base(v)) {
			continue
		}
		rel, _ := filepath.Rel(filepath.Join(dir, root), v)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		id := parts[0] + "/" + parts[1]
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		out[id][parts[2]] = true
	}
	return out
}

// checkOneKind: revoked.json names <id>@<version> without a kind, and both kinds are published under packs/<id>/. So an id is a plugin's or a
// pack's for good (the signer also refuses an id that was published as the other kind). A revoked version whose folder is not here, while others
// of its id are, is only noted: bad code may be deleted, a file may have gone out alone, and a revocation never waits for a folder.
func checkOneKind(p *problems, notes *[]string, dir string, revoked []string) {
	folders := map[string]map[string]map[string]bool{"plugins": versionFolders(dir, "plugins"), "packs": versionFolders(dir, "packs")}
	for id := range folders["packs"] {
		if folders["plugins"][id] != nil {
			p.add("packs/"+id, "%s is a plugin already — a pack takes another name", id)
		}
	}
	for _, x := range revoked {
		id, ver, _ := strings.Cut(x, "@")
		for _, root := range []string{"plugins", "packs"} {
			if vers := folders[root][id]; vers != nil && !vers[ver] {
				*notes = append(*notes, fmt.Sprintf("revoked.json: %s has no folder under %s/%s: it is revoked all the same — is the line right?", x, root, id))
			}
		}
	}
}
