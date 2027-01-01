package gatectl

import "testing"

func TestSourceURL(t *testing.T) {
	ok := map[string]string{
		"https://github.com/fromix-de/patchgate/releases/latest/download/": "https://github.com/fromix-de/patchgate/releases/latest/download",
		"http://mirror.example:8080/fromix":                                "http://mirror.example:8080/fromix",
	}
	for in, want := range ok {
		if got, ok := SourceURL(in); !ok || got != want {
			t.Errorf("SourceURL(%q) = %q, %t", in, got, ok)
		}
	}
	for _, bad := range []string{"ftp://x/y", "https://user:pw@x/y", "https://x/y?z=1", "https://x/$(id)", "https://x/a b", "file:///etc", ""} {
		if _, ok := SourceURL(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNames(t *testing.T) {
	for name, want := range map[string]bool{"SHA256.sig": true, "syspatch80-001_x.tgz": true, "": false, ".hidden": false, "a/b": false, "a b": false, "-f": false} {
		if ValidImport(name) != want {
			t.Errorf("ValidImport(%q) = %t", name, !want)
		}
	}
	for name, want := range map[string]string{
		"gateos-proxy-a-20270101-010203.gbk": "gateos-proxy-a-", "gateos-a-20270101-010203.gbk.partial": "",
		"../gateos-a-20270101-010203.gbk": "", "other-20270101-010203.gbk": "", "": "",
	} {
		if got := BackupOf(name); got != want {
			t.Errorf("BackupOf(%q) = %q", name, got)
		}
	}
}
