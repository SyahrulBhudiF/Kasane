package webdav

import (
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// ID is the slash-separated path below the selected collection. The root is
// "/". WebDAV has no provider-wide stable object identity, so a rename is
// observed as a removal plus a create; this limitation is documented rather
// than hidden behind a synthetic ID.
func validID(id storage.ObjectID) (string, error) {
	raw := string(id)
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: invalid WebDAV object ID %q", storage.ErrInvalidRequest, raw)
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	if raw == "/" {
		return raw, nil
	}
	clean := path.Clean(raw)
	if clean != raw || strings.HasPrefix(clean, "/../") || strings.HasSuffix(clean, "/") {
		return "", fmt.Errorf("%w: invalid WebDAV object ID %q", storage.ErrInvalidRequest, raw)
	}
	for _, part := range strings.Split(strings.TrimPrefix(clean, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%w: invalid WebDAV object ID %q", storage.ErrInvalidRequest, raw)
		}
	}
	return clean, nil
}

func joinID(parent storage.ObjectID, name string) (storage.ObjectID, error) {
	if !storage.ValidName(name) {
		return "", fmt.Errorf("%w: invalid name %q", storage.ErrInvalidRequest, name)
	}
	base, err := validID(parent)
	if err != nil {
		return "", err
	}
	if base == "/" {
		return storage.ObjectID("/" + name), nil
	}
	return storage.ObjectID(base + "/" + name), nil
}

func parentID(id storage.ObjectID) storage.ObjectID {
	p := path.Dir(string(id))
	if p == "." || p == "" {
		return "/"
	}
	return storage.ObjectID(p)
}

func nameOf(id storage.ObjectID) string {
	if id == "/" {
		return ""
	}
	return path.Base(string(id))
}

// urlFor resolves one object ID below the configured collection. URL.Path
// escapes names when the request is written; callers never concatenate raw
// names into a URL.
func (a *Adapter) urlFor(id storage.ObjectID) (*url.URL, error) {
	clean, err := validID(id)
	if err != nil {
		return nil, err
	}
	u := *a.base
	u.Path = strings.TrimSuffix(a.base.Path, "/") + clean
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return &u, nil
}

// idForHref maps a PROPFIND href back to a path below the collection. A
// response outside the selected collection is rejected rather than exposed as
// a sync path.
func (a *Adapter) idForHref(href string) (storage.ObjectID, error) {
	ref, err := url.Parse(href)
	if err != nil {
		return "", fmt.Errorf("%w: invalid WebDAV href", storage.ErrInvalidRequest)
	}
	absolute := a.base.ResolveReference(ref)
	if !strings.EqualFold(absolute.Host, a.base.Host) || !strings.EqualFold(absolute.Scheme, a.base.Scheme) {
		return "", fmt.Errorf("%w: WebDAV href leaves the configured host", storage.ErrNotVisible)
	}
	basePath := strings.TrimSuffix(a.base.Path, "/")
	hrefPath := absolute.Path
	if basePath == "" || basePath == "/" {
		if hrefPath == "/" {
			return "/", nil
		}
		rel := strings.TrimPrefix(hrefPath, "/")
		if rel == "" || strings.HasPrefix(rel, "../") {
			return "", fmt.Errorf("%w: WebDAV href leaves the selected collection", storage.ErrNotVisible)
		}
		return checkedHrefID("/" + path.Clean(rel))
	}
	if hrefPath == basePath {
		return "/", nil
	}
	if !strings.HasPrefix(hrefPath, basePath+"/") {
		return "", fmt.Errorf("%w: WebDAV href leaves the selected collection", storage.ErrNotVisible)
	}
	rel := strings.TrimPrefix(hrefPath, basePath)
	if rel == "" || rel == "/" {
		return "/", nil
	}
	return checkedHrefID(path.Clean(rel))
}

func checkedHrefID(candidate string) (storage.ObjectID, error) {
	if candidate == "" || !strings.HasPrefix(candidate, "/") {
		return "", fmt.Errorf("%w: WebDAV href leaves the selected collection", storage.ErrNotVisible)
	}
	clean, err := validID(storage.ObjectID(candidate))
	if err != nil {
		return "", fmt.Errorf("%w: WebDAV href is not a valid object ID", storage.ErrNotVisible)
	}
	return storage.ObjectID(clean), nil
}
