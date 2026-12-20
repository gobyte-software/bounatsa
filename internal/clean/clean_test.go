package clean

import "testing"

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"All Systems Operational":      "All Systems Operational",
		"Αθήνα · μπουνάτσα ● ◐":        "Αθήνα · μπουνάτσα ● ◐",
		"two\nlines\tand a tab\r\n":    "two lines and a tab  ",
		"\x1b[31mred\x1b[0m":           "[31mred[0m",
		"title\x1b]0;pwned\x07":        "title]0;pwned",
		"clip\x1b]52;c;ZXZpbA==\x1b\\": "clip]52;c;ZXZpbA==\\",
		"c1 \u009b31m csi":             "c1 31m csi",
		"bad utf8 \xff\xfe end":        "bad utf8  end",
		"file\u202Egnp.exe":            "filegnp.exe",
		"zero\u200Bwidth":              "zerowidth",
		"":                             "",
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}
