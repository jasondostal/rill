package visibility

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLiteralBoundaries(t *testing.T) {
	f, err := New([]string{"private studio", "hr"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"Private Studio", "private.studio", "PrivateStudio", "PRIVATE_STUDIO", "Project: HR", "hr-review", "Private\nStudio"} {
		if !f.Excludes(value) {
			t.Errorf("missed %q", value)
		}
	}
	for _, value := range []string{"private", "private studios", "three", "thread", "hour"} {
		if f.Excludes(value) {
			t.Errorf("rejected %q", value)
		}
	}
	var none *Filter
	if none.Memory("") != "" || none.Excludes("anything") {
		t.Error("nil filter must have no effect")
	}
	for _, bad := range []string{"", " ", "a/b", "a%v", "x; DROP", ".*", "x\n", "a|b"} {
		if _, e := New([]string{bad}); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestConfiguredFilterIsRequired(t *testing.T) {
	file := filepath.Join(t.TempDir(), "view.json")
	t.Setenv(Env, file)
	if _, err := Load(); err == nil {
		t.Fatal("missing policy ignored")
	}
	for _, value := range []string{"null", "[]", "{}", `["ok"] ["another"]`} {
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Fatal("malformed policy ignored")
		}
	}
	if err := os.WriteFile(file, []byte(`["studio"]`), 0600); err != nil {
		t.Fatal(err)
	}
	if v, err := Load(); err != nil || !v.Excludes("Studio") {
		t.Fatal("filter not loaded")
	}
}
