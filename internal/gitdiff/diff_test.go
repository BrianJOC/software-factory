package gitdiff

import "testing"

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"src/exports/**", "src/exports/repo.go", true},
		{"src/exports/**", "src/exports/sub/deep/repo.go", true},
		{"src/exports/**", "src/other/repo.go", false},
		{"**/*.go", "internal/gate/receipt.go", true},
		{"**/*.go", "README.md", false},
		{"internal/*/diff.go", "internal/gitdiff/diff.go", true},
		{"src/api/routes.go", "src/api/routes.go", true},
		{"src/api/routes.go", "src/api/other.go", false},
	}
	for _, tc := range cases {
		got := MatchGlob(tc.pattern, tc.target)
		if got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	diff := `diff --git a/internal/foo_test.go b/internal/foo_test.go
index 111..222 100644
--- a/internal/foo_test.go
+++ b/internal/foo_test.go
@@ -10,2 +10,2 @@ func TestFoo(t *testing.T) {
-	t.Fatalf("must not fail")
+	t.Skip("temporary")
`
	files := ParseUnifiedDiff(diff)
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	if files[0].Path != "internal/foo_test.go" {
		t.Fatalf("unexpected path: %q", files[0].Path)
	}
	if len(files[0].Deleted) != 1 || files[0].Deleted[0].LineNo != 10 {
		t.Fatalf("unexpected deleted lines: %#v", files[0].Deleted)
	}
	if len(files[0].Added) != 1 || files[0].Added[0].LineNo != 10 {
		t.Fatalf("unexpected added lines: %#v", files[0].Added)
	}
}
