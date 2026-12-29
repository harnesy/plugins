package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const packAnswer = `{"ok": true, "kind": "pack", "id": "harnsy/deals", "version": "1.0.0", "harnsy": ">=0.12.0", "manifest_sha256": "abc123", "card": {}}`

// packCatalog writes a catalog with one pack harnsy/deals 1.0.0 beside the plugin acme/crm.
func packCatalog(t *testing.T, edit func(write func(rel, content string))) string {
	t.Helper()
	return catalog(t, func(w func(string, string)) {
		w("publishers/harnsy.json", `{"name": "harnsy", "description": "d", "github": ["butschster"], "github_ids": [773481]}`)
		w("packs/harnsy/deals/1.0.0/pack.yaml", "name: deals\nversion: 1.0.0\n")
		w("packs/harnsy/deals/1.0.0/schedules/weekly.yaml", "title: { ru: \"Сделки\", en: \"Deals\", es: \"Negocios\" }\n")
		if edit != nil {
			edit(w)
		}
	})
}

// both answers `plugin …` as a plugin's check and `bundle …` as a pack's.
func both(t *testing.T, pack string) string {
	t.Helper()
	plugin, bundle := fakeHarnsy(t, goodAnswer), fakeHarnsy(t, pack)
	f := filepath.Join(t.TempDir(), "harnsy")
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"bundle build\") while [ $# -gt 0 ]; do [ \"$1\" = -o ] && out=\"$2\"; shift; done; echo x > \"$out\";;\nbundle*) exec " + bundle + " \"$@\";;\n*) exec " + plugin + " \"$@\";;\nesac\n"
	if err := os.WriteFile(f, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestGoodPackPasses(t *testing.T) {
	var p problems
	var notes []string
	plugins, packs := checkTree(&p, &notes, packCatalog(t, nil), options{harnsy: both(t, packAnswer)}, nil, account{})
	if len(p.list) != 0 || plugins != 1 || packs != 1 || !strings.Contains(strings.Join(notes, "\n"), "manifest_sha256 abc123") {
		t.Fatalf("%d plugins, %d packs\n%s\nnotes %v", plugins, packs, strings.Join(p.list, "\n"), notes)
	}
}

func TestPackFileRules(t *testing.T) {
	h := both(t, packAnswer)
	at := "packs/harnsy/deals/1.0.0/"
	for name, c := range map[string]struct {
		edit func(func(string, string))
		want string
	}{
		"another publisher":    {func(w func(string, string)) { w("packs/acme/deals/1.0.0/pack.yaml", "x") }, "publisher `harnsy` only"},
		"a bad version":        {func(w func(string, string)) { w("packs/harnsy/deals/v1/pack.yaml", "x") }, "want packs/<publisher>"},
		"a file for a version": {func(w func(string, string)) { w("packs/harnsy/deals/notes.md", "x") }, "not a version folder"},
		"no pack.yaml":         {func(w func(string, string)) { w("packs/harnsy/other/1.0.0/readme.md", "x") }, "a folder with pack.yaml"},
		"a large pack.yaml":    {func(w func(string, string)) { w(at+"pack.yaml", strings.Repeat("a: b\n", maxPackYAML/5+1)) }, "at most 262144"},
		"a hidden file":        {func(w func(string, string)) { w(at+".env", "A=1") }, "refuses this name"},
		"a Cyrillic name":      {func(w func(string, string)) { w(at+"docs/Сделки.md", "x") }, "refuses this name"},
		"a device name":        {func(w func(string, string)) { w(at+"docs/con.md", "x") }, "refuses this name"},
		"a manifest":           {func(w func(string, string)) { w(at+"manifest.json", "{}") }, "leave it out"},
		"a signature":          {func(w func(string, string)) { w(at+"signatures/catalog.jws", "a.b.c") }, "leave it out"},
		"a secret":             {func(w func(string, string)) { w(at+"a.md", "ghp_"+strings.Repeat("a", 36)) }, "key or token"},
		"a secret in data":     {func(w func(string, string)) { w(at+"a.png", "\x00ghp_"+strings.Repeat("a", 36)) }, "key or token"},
		"plain http":           {func(w func(string, string)) { w(at+"a.md", "http://example.com/") }, "plain http"},
		"too large":            {func(w func(string, string)) { w(at+"a.md", strings.Repeat("a", maxVersion+1)) }, "bytes in all"},
	} {
		t.Run(name, func(t *testing.T) { want(t, run(t, packCatalog(t, c.edit), h), c.want) })
	}
	t.Run("a link", func(t *testing.T) {
		dir := packCatalog(t, nil)
		os.Symlink("/etc/passwd", filepath.Join(dir, at+"l.md"))
		want(t, run(t, dir, h), "symbolic link")
	})
}

func TestPackAnswers(t *testing.T) {
	dir := packCatalog(t, nil)
	for name, c := range map[string]struct{ answer, want string }{
		"refused":       {`{"ok": false, "kind": "pack", "error": {"code": "pack_format", "message": "every text in ru, en, es", "lines": ["pack.yaml: listing.title lacks es"]}}`, "listing.title lacks es"},
		"an old harnsy": {"error: --json is not for a bundle of kind pack", "harnsy 0.12 or newer"},
		"another id":    {strings.Replace(packAnswer, "harnsy/deals", "harnsy/other", 1), "but the path says"},
		"another ver":   {strings.Replace(packAnswer, `"version": "1.0.0"`, `"version": "1.0.1"`, 1), "but the path says"},
		"a plugin":      {strings.Replace(packAnswer, `"kind": "pack"`, `"kind": "plugin"`, 1), "not a pack"},
	} {
		t.Run(name, func(t *testing.T) { want(t, run(t, dir, both(t, c.answer)), c.want) })
	}
}

func TestAnIdIsOneKinds(t *testing.T) {
	h := both(t, packAnswer)
	want(t, run(t, packCatalog(t, func(w func(string, string)) { w("plugins/harnsy/deals/0.1.0/plugin.yaml", "name: deals\n") }), h), "is a plugin already")
	revoke := func(x string) ([]string, []string) {
		var p problems
		var notes []string
		checkTree(&p, &notes, packCatalog(t, func(w func(string, string)) { w("revoked.json", `["`+x+`"]`) }), options{harnsy: h}, nil, account{})
		return p.list, notes
	}
	// a version without its folder is revoked all the same: the revocation does not wait, a note asks whether the line is right
	for x, note := range map[string]string{"harnsy/deals@1.0.0": "", "acme/crm@1.0.0": "", "acme/gone@1.0.0": "",
		"harnsy/deals@0.9.0": "harnsy/deals@0.9.0 has no folder under packs/harnsy/deals", "acme/crm@0.9.0": "acme/crm@0.9.0 has no folder under plugins/acme/crm"} {
		got, notes := revoke(x)
		if all := strings.Join(notes, "\n"); len(got) != 0 || strings.Contains(all, "has no folder") != (note != "") || !strings.Contains(all, note) {
			t.Fatalf("%s: %v\nnotes %v", x, got, notes)
		}
	}
}

func TestPackPullRequest(t *testing.T) {
	base := packCatalog(t, nil)
	owner := account{"butschster", 773481}
	pr := func(who account, edit func(func(string, string))) []string {
		var p problems
		checkPullRequest(&p, packCatalog(t, edit), base, who)
		return p.list
	}
	next := func(w func(string, string)) { w("packs/harnsy/deals/1.1.0/pack.yaml", "x") }
	if got := pr(owner, next); len(got) != 0 {
		t.Fatalf("a new version of a pack: %v", got)
	}
	want(t, pr(account{"mallory", 7}, next), "belongs to butschster")
	want(t, pr(owner, func(w func(string, string)) { w("packs/harnsy/deals/1.0.0/pack.yaml", "x") }), "never changes")
	want(t, pr(owner, func(w func(string, string)) {
		next(w)
		w("plugins/harnsy/x/1.0.0/plugin.yaml", "x")
	}), "one pull request, one version")
	if got := changedVersions(packCatalog(t, next), base); len(got) != 1 || !got["packs/harnsy/deals/1.1.0"] {
		t.Fatalf("changed: %v", got)
	}
}
