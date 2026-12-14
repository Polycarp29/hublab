package api

import (
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"labhub/internal/proto"
)

// What the file viewer may show, by extension. Nothing here can run as a page
// of ours: everything else, HTML included, is sent as plain text.
var viewTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".svg": "image/svg+xml", ".bmp": "image/bmp", ".ico": "image/x-icon", ".avif": "image/avif",
	".mp3": "audio/mpeg", ".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".3gp": "video/3gpp", ".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska", ".mov": "video/quicktime", ".ogv": "video/ogg",
	".pdf": "application/pdf",
}

// viewFile serves a file to the viewer: in place rather than as a download,
// and in parts, so that a video can be skipped through.
func (api *API) viewFile(w http.ResponseWriter, r *http.Request, name, p string) {
	parts := api.gw.Supports(name, proto.FeatureRanges) == nil
	offset, length, ranged := parseRange(r.Header.Get("Range"))
	ranged = ranged && parts
	if !ranged {
		offset, length = 0, 0
	}

	started := false
	begin := func(size, total int64) io.Writer {
		started = true
		if offset == 0 {
			api.auditFiles(r, name, "View "+p)
		}
		h := w.Header()
		viewHeaders(h, p)
		if parts {
			h.Set("Accept-Ranges", "bytes")
		}
		if size >= 0 {
			h.Set("Content-Length", fmt.Sprint(size))
		}
		if ranged && size > 0 && total >= offset+size {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+size-1, total))
			w.WriteHeader(http.StatusPartialContent)
		}
		return w
	}
	var err error
	if ranged {
		err = api.gw.DownloadPart(r.Context(), name, p, offset, length, begin)
	} else {
		err = api.gw.Download(r.Context(), name, p, func(size int64) io.Writer { return begin(size, size) })
	}
	if err == nil {
		return
	}
	if started { // often just the viewer being closed
		panic(http.ErrAbortHandler)
	}
	api.filesErr(w, name, err)
}

// viewHeaders are for showing a file in place, so that it can't run as a page of ours.
func viewHeaders(h http.Header, p string) {
	ctype := viewTypes[strings.ToLower(path.Ext(p))]
	if ctype == "" {
		ctype = "text/plain; charset=utf-8"
	}
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", "inline")
	h.Set("Cache-Control", "no-store")
	if ctype == "application/pdf" { // shown in a frame by the browser's own viewer
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; media-src 'self'; sandbox; frame-ancestors 'none'")
	}
}

// parseRange understands "bytes=a-b" and "bytes=a-". Anything else is
// answered with the whole file, as HTTP allows. length 0 = to the end.
func parseRange(s string) (offset, length int64, ok bool) {
	s, ok = strings.CutPrefix(s, "bytes=")
	from, to, dash := strings.Cut(s, "-")
	if !ok || !dash {
		return 0, 0, false
	}
	offset, err := strconv.ParseInt(from, 10, 64)
	if err != nil || offset < 0 {
		return 0, 0, false
	}
	if to == "" {
		return offset, 0, true
	}
	end, err := strconv.ParseInt(to, 10, 64)
	if err != nil || end < offset || end-offset+1 <= 0 {
		return 0, 0, false
	}
	return offset, end - offset + 1, true
}
