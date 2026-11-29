package githubrepo

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	valid := map[string]string{
		"":                                               "",
		"   ":                                            "",
		"sarus3749/wledger":                              "sarus3749/wledger",
		"  sarus3749/wledger  ":                          "sarus3749/wledger",
		"sarus3749/wledger/":                             "sarus3749/wledger",
		"sarus3749/wledger.git":                          "sarus3749/wledger",
		"github.com/sarus3749/wledger":                   "sarus3749/wledger",
		"GitHub.com/sarus3749/wledger":                   "sarus3749/wledger",
		"www.github.com/sarus3749/wledger":               "sarus3749/wledger",
		"https://github.com/sarus3749/wledger":           "sarus3749/wledger",
		"http://github.com/sarus3749/wledger":            "sarus3749/wledger",
		"https://www.github.com/sarus3749/wledger/":      "sarus3749/wledger",
		"https://github.com/sarus3749/wledger.git":       "sarus3749/wledger",
		"https://github.com/sarus3749/wledger/tree/main": "sarus3749/wledger",
		"https://github.com/sarus3749/wledger/issues/4":  "sarus3749/wledger",
		"https://github.com/sarus3749/wledger?tab=x#a":   "sarus3749/wledger",
		"git@github.com:sarus3749/wledger.git":           "sarus3749/wledger",
		"git@github.com:sarus3749/wledger":               "sarus3749/wledger",
		"ssh://git@github.com/sarus3749/wledger.git":     "sarus3749/wledger",
		"git://github.com/sarus3749/wledger.git":         "sarus3749/wledger",
		"tuxedocurly/wledger":                            "tuxedocurly/wledger",
		"a/b":                                            "a/b",
		"My-Org/my.repo_name-1":                          "My-Org/my.repo_name-1",
	}
	for in, want := range valid {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	invalid := []string{
		"wledger",                             // no owner
		"/wledger",                            // empty owner
		"owner/",                              // empty repo
		"owner/repo extra",                    // space
		"-owner/repo",                         // owner cannot start with a hyphen
		"owner-/repo",                         // ...or end with one
		"own er/repo",                         // space in owner
		"owner/re po",                         // space in repo
		"owner/..",                            // reserved name
		"owner/.",                             // reserved name
		"owner/.git",                          // empty after trimming .git
		strings.Repeat("a", 40) + "/repo",     // owner longer than 39
		"owner/" + strings.Repeat("r", 101),   // repo longer than 100
		"https://gitlab.com/owner/repo",       // another host
		"https://github.com.evil.example/o/r", // look-alike host
		"https://evil.example/github.com/o/r", // host is not github
		"git@gitlab.com:owner/repo.git",       // another host over ssh
		"ftp://github.com/owner/repo",         // unsupported scheme
		"javascript:alert(1)",                 // not a repository at all
		"https://github.com/owner",            // missing repo
		"https://github.com/",                 // nothing
		"gitlab.com/owner/repo",               // another host without scheme
		"owner/repo\n",                        // newline only trimmed at the ends: inner ok? this one trims to valid
	}
	for _, in := range invalid {
		got, err := Normalize(in)
		if in == "owner/repo\n" {
			// Trailing whitespace is trimmed, so this is simply valid.
			if err != nil || got != "owner/repo" {
				t.Errorf("trailing newline should be trimmed, got %q, %v", got, err)
			}
			continue
		}
		if err == nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("Normalize(%q) = %q, %v; want ErrInvalid", in, got, err)
		}
	}
}

func TestURL(t *testing.T) {
	if got := URL("sarus3749/wledger"); got != "https://github.com/sarus3749/wledger" {
		t.Errorf("URL = %q", got)
	}
	for _, in := range []string{"", "not a repo", "https://gitlab.com/o/r"} {
		if got := URL(in); got != "" {
			t.Errorf("URL(%q) = %q, want empty", in, got)
		}
	}
}
