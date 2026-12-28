package agent

import (
	"testing"
)

func TestCleanAppRelPath(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{".", "", false},
		{"/", "", false},
		{"app/Http/Controllers/UserController.php", "app/Http/Controllers/UserController.php", false},
		{"/app/Models/User.php", "app/Models/User.php", false},
		{"resources/views/welcome.blade.php", "resources/views/welcome.blade.php", false},
		{`resources\views\welcome.blade.php`, "resources/views/welcome.blade.php", false},
		{"storage/../.env", "", true},
		{"../etc/passwd", "", true},
		{"app/../../etc/passwd", "", true},
		{`..\..\windows`, "", true},
		{"bad\x00name", "", true},
	}
	for _, tc := range cases {
		got, err := cleanAppRelPath(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("cleanAppRelPath(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("cleanAppRelPath(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("cleanAppRelPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseContainerUser(t *testing.T) {
	cases := []struct {
		in       string
		uid, gid int
	}{
		{"", 0, 0},
		{"1000:1000", 1000, 1000},
		{"1000", 1000, 1000},
		{"101:102", 101, 102},
		{"node", 0, 0},
		{"1000:", 1000, 1000},
	}
	for _, tc := range cases {
		uid, gid := parseContainerUser(tc.in)
		if uid != tc.uid || gid != tc.gid {
			t.Errorf("parseContainerUser(%q) = %d:%d, want %d:%d", tc.in, uid, gid, tc.uid, tc.gid)
		}
	}
}

func TestParseFindOutput(t *testing.T) {
	out := "d\t4096\t1798448400.0000000000\t0755\tapp\n" +
		"f\t1234\t1798448400.5000000000\t0644\tcomposer.json\n" +
		"l\t9\t1798448400.0000000000\t0777\tstorage\n"
	entries, err := parseFindOutput(out, "sub")
	if err != nil {
		t.Fatalf("parseFindOutput: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(entries))
	}
	sortFileEntries(entries)
	if entries[0].Name != "app" || !entries[0].IsDir || entries[0].Path != "sub/app" || entries[0].Mode != "0755" {
		t.Errorf("unexpected dir entry: %+v", entries[0])
	}
	if entries[1].Name != "composer.json" || entries[1].IsDir || entries[1].Size != 1234 || entries[1].Mode != "0644" {
		t.Errorf("unexpected file entry: %+v", entries[1])
	}
	if entries[2].Name != "storage" || !entries[2].IsSymlink || entries[2].IsDir {
		t.Errorf("unexpected symlink entry: %+v", entries[2])
	}
	if entries[0].ModTime.Unix() != 1798448400 {
		t.Errorf("unexpected mod time: %v", entries[0].ModTime)
	}
	// File names containing newlines make the tab-separated lines ambiguous;
	// the caller falls back to the archive listing in that case.
	if _, err := parseFindOutput("f\t1\t0\t0644\tbad\nname\n", ""); err == nil {
		t.Error("expected an error for an ambiguous find line")
	}
}
