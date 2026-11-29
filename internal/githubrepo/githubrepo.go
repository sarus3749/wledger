// Package githubrepo parses and links GitHub repositories written in the usual ways.
// It has no dependencies so that both the services and the page templates can use it.
package githubrepo

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ErrInvalid is returned for a value that is not a GitHub repository.
var ErrInvalid = errors.New("invalid GitHub repository")

var (
	githubOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	githubRepoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// Normalize turns the ways people write a GitHub repository into the canonical
// "owner/repo". It accepts "owner/repo", "github.com/owner/repo", https/http URLs (extra
// path such as /tree/main, query and fragment are ignored), "git@github.com:owner/repo.git"
// and "ssh://git@github.com/owner/repo.git". An empty value means "no repository" and
// returns "". Anything else, including other hosts, returns an ErrInvalid error.
func Normalize(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}

	path := value
	switch {
	case strings.HasPrefix(value, "git@"):
		// scp-like form: git@github.com:owner/repo.git
		host, rest, ok := strings.Cut(strings.TrimPrefix(value, "git@"), ":")
		if !ok || !strings.EqualFold(host, "github.com") {
			return "", invalidRepo(raw)
		}
		path = rest
	case strings.Contains(value, "://"):
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh" && u.Scheme != "git") {
			return "", invalidRepo(raw)
		}
		if host := strings.ToLower(u.Hostname()); host != "github.com" && host != "www.github.com" {
			return "", invalidRepo(raw)
		}
		path = u.Path
	default:
		lower := strings.ToLower(value)
		for _, prefix := range []string{"www.github.com/", "github.com/"} {
			if strings.HasPrefix(lower, prefix) {
				path = value[len(prefix):]
				break
			}
		}
		// A bare "something.com/owner/repo" is some other host, not an owner/repo pair.
		if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") && path == value && strings.Count(path, "/") >= 2 {
			return "", invalidRepo(raw)
		}
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		return "", invalidRepo(raw)
	}
	owner := parts[0]
	repo := strings.TrimSuffix(parts[1], ".git")
	if !githubOwnerPattern.MatchString(owner) || !githubRepoPattern.MatchString(repo) || repo == "." || repo == ".." {
		return "", invalidRepo(raw)
	}
	return owner + "/" + repo, nil
}

func invalidRepo(raw string) error {
	return fmt.Errorf("%w: %q is not a GitHub repository (use owner/repo or a github.com URL)", ErrInvalid, strings.TrimSpace(raw))
}

// URL returns the web address of a stored "owner/repo", or "" when it is empty or malformed.
func URL(repo string) string {
	normalized, err := Normalize(repo)
	if err != nil || normalized == "" {
		return ""
	}
	return "https://github.com/" + normalized
}
