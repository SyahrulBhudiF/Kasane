package webdav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:">
  <d:prop>
    <d:displayname/>
    <d:resourcetype/>
    <d:getcontentlength/>
    <d:getlastmodified/>
    <d:getetag/>
  </d:prop>
</d:propfind>`

const maxPropfindBytes = 8 << 20

type multistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href     string      `xml:"href"`
	Propstat []davStatus `xml:"propstat"`
}

type davStatus struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	DisplayName  string `xml:"displayname"`
	Length       string `xml:"getcontentlength"`
	LastModified string `xml:"getlastmodified"`
	ETag         string `xml:"getetag"`
	ResourceType struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

func (a *Adapter) propfind(ctx context.Context, id storage.ObjectID, depth string) ([]storage.Object, error) {
	u, err := a.urlFor(id)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", u.String(), strings.NewReader(propfindBody))
	if err != nil {
		return nil, fmt.Errorf("%w: build WebDAV PROPFIND", storage.ErrInvalidRequest)
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: WebDAV PROPFIND failed", storage.ErrRetryable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, readStatus(resp)
	}
	var doc multistatus
	decoder := xml.NewDecoder(io.LimitReader(resp.Body, maxPropfindBytes))
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: decode WebDAV PROPFIND", storage.ErrInvalidRequest)
	}
	if len(doc.Responses) == 0 {
		return nil, fmt.Errorf("%w: WebDAV PROPFIND returned no objects", storage.ErrNotFound)
	}
	out := make([]storage.Object, 0, len(doc.Responses))
	for _, response := range doc.Responses {
		objID, err := a.idForHref(response.Href)
		if err != nil {
			if errors.Is(err, storage.ErrNotVisible) && depth == "1" {
				continue
			}
			return nil, err
		}
		prop := successfulProp(response.Propstat)
		kind := storage.KindFile
		if prop.ResourceType.Collection != nil {
			kind = storage.KindFolder
		}
		size := int64(0)
		if kind == storage.KindFile && prop.Length != "" {
			size, _ = strconv.ParseInt(strings.TrimSpace(prop.Length), 10, 64)
		}
		var modTime time.Time
		if prop.LastModified != "" {
			modTime, _ = http.ParseTime(prop.LastModified)
		}
		revision := strongETag(prop.ETag)
		if revision == "" {
			// A missing or weak ETag is still useful for observation, but
			// strongRevision rejects it for conditional writes.
			revision = fmt.Sprintf("%d:%d", size, modTime.UnixNano())
		}
		name := strings.TrimSpace(prop.DisplayName)
		if name == "" {
			name = nameOf(objID)
		}
		if objID == "/" {
			name = a.rootName
		}
		out = append(out, storage.Object{
			ID: objID, Parent: parentID(objID), Name: name, Kind: kind,
			Revision: storage.Revision(revision), Size: size, ModTime: modTime,
		})
	}
	return out, nil
}

func successfulProp(stats []davStatus) davProp {
	for _, stat := range stats {
		if strings.Contains(stat.Status, " 200 ") || strings.HasSuffix(stat.Status, " 200") {
			return stat.Prop
		}
	}
	if len(stats) != 0 {
		return stats[0].Prop
	}
	return davProp{}
}
