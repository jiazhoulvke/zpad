package stats

import "testing"

func TestMajorMinor(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"15.3.1", "15.3"},
		{"15.3", "15.3"},
		{"15", "15"},
		{" 15.3.1 ", "15.3"},
		{"", ""},
	} {
		if got := majorMinor(tc.in); got != tc.want {
			t.Errorf("majorMinor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatWindowsVersion(t *testing.T) {
	for _, tc := range []struct {
		build, display, want string
	}{
		{"22631", "23H2", "11 23H2"},
		{"19045", "22H2", "10 22H2"},
		{"22631", "", "11 22631"},
		{"19045", "", "10 19045"},
		{"", "23H2", "23H2"},
		{"", "", ""},
	} {
		if got := formatWindowsVersion(tc.build, tc.display); got != tc.want {
			t.Errorf("formatWindowsVersion(%q, %q) = %q, want %q", tc.build, tc.display, got, tc.want)
		}
	}
}

func TestParseOSRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want string
	}{
		{
			name: "ubuntu",
			data: "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\n",
			want: "Ubuntu 24.04",
		},
		{
			name: "quoted and comments",
			data: "# a comment\nID=debian\nVERSION_ID=\"12\"\n",
			want: "debian 12",
		},
		{
			name: "version only",
			data: "VERSION_ID=12\n",
			want: "12",
		},
		{
			name: "name only",
			data: "NAME=Alpine\n",
			want: "Alpine",
		},
		{
			name: "empty",
			data: "\n",
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseOSRelease([]byte(tc.data)); got != tc.want {
				t.Fatalf("parseOSRelease() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSanitizeVersion(t *testing.T) {
	if got := sanitizeVersion(" 15.3\n"); got != "15.3" {
		t.Errorf("sanitizeVersion() = %q", got)
	}
	long := make([]byte, 80)
	for i := range long {
		long[i] = 'a'
	}
	if got := sanitizeVersion(string(long)); len(got) != 64 {
		t.Errorf("sanitizeVersion() length %d, want 64", len(got))
	}
}
