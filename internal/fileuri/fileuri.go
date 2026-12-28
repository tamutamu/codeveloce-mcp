// Package fileuri converts between local paths and the file URIs exchanged
// with language servers. Every conversion goes through here: a URI built by
// hand ("file://" + path) breaks on Windows drives, spaces and reserved
// characters, and servers spell the same file differently.
package fileuri

import (
	"net/url"
	"path"
	"runtime"
	"strings"
)

const onWindows = runtime.GOOS == "windows"

// FromPath is the file URI of an absolute local path.
func FromPath(path string) string { return fromPath(path, onWindows) }

// ToPath is the local path of a file URI, or false for any other URI.
func ToPath(uri string) (string, bool) { return toPath(uri, onWindows) }

// Key is the same for every spelling of one file's URI (file:///C:/a.ts and
// file:///c%3A/a.ts), for use as a map key. Other URIs are returned unchanged.
func Key(uri string) string { return key(uri, onWindows) }

func fromPath(path string, windows bool) string {
	u := url.URL{Scheme: "file", Path: path}
	if windows {
		u.Path = strings.ReplaceAll(path, `\`, "/")
		if rest, ok := strings.CutPrefix(u.Path, "//"); ok {
			host, share, _ := strings.Cut(rest, "/")
			u.Host, u.Path = host, "/"+share
		} else if hasDrive(u.Path) {
			u.Path = "/" + u.Path
		}
	}
	return u.String()
}

func toPath(uri string, windows bool) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	if !windows {
		return u.Path, true
	}
	p := u.Path
	if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p
	} else if strings.HasPrefix(p, "/") && hasDrive(p[1:]) {
		p = p[1:]
	}
	return strings.ReplaceAll(p, "/", `\`), true
}

func key(uri string, windows bool) string {
	p, ok := toPath(uri, windows)
	if !ok {
		return uri
	}
	if windows {
		if hasDrive(p) {
			p = strings.ToUpper(p[:1]) + p[1:]
		}
		return p
	}
	return path.Clean(p)
}

func hasDrive(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}
