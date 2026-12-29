package spearedr

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/privatefile"
)

// Route can only be provisioned with the worker. No API accepts mappings.
type Route struct {
	CertificateThumbprint string    `json:"certificateThumbprint"`
	WorkspaceID           int64     `json:"workspaceId"`
	Workspace             string    `json:"workspace"`
	ApplicationID         string    `json:"applicationId"`
	BindingID             int64     `json:"bindingId"`
	BindingRevision       int64     `json:"bindingRevision"`
	SourceID              int64     `json:"sourceId"`
	DeviceRef             string    `json:"deviceRef"`
	Dedicated             bool      `json:"dedicated"`
	ValidUntil            time.Time `json:"validUntil"`
}

type config struct {
	Protocol string  `json:"protocol"`
	Routes   []Route `json:"routes"`
}

type Client struct {
	dir    os.FileInfo
	file   os.FileInfo
	path   string
	routes []Route
}

var (
	slugPattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,59}$")
	appPattern  = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,128}$")
	errConfig   = errors.New("invalid or ambiguous Spear EDR mapping")
)

// Load never takes a network target from the config. Both files are in the
// same operator-owned private directory. Replacements revoke the loaded grant.
func Load(path string) (*Client, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errConfig
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || !privatefile.OwnerOnly(filepath.Dir(path), dir) {
		return nil, errConfig
	}
	file, e := os.Lstat(path)
	if e != nil || !file.Mode().IsRegular() || !privatefile.OwnerOnly(path, file) || file.Size() > 65536 {
		return nil, errConfig
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, errConfig
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !os.SameFile(stat, file) || !privatefile.OwnerOnly(path, stat) {
		return nil, errConfig
	}
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	var c config
	if e != nil || len(raw) > 65536 || !strict(raw, &c) || c.Protocol != Protocol || len(c.Routes) < 1 || len(c.Routes) > 32 {
		return nil, errConfig
	}
	sources, bindings, devices := map[int64]bool{}, map[int64]bool{}, map[string]bool{}
	certs := map[string]bool{}
	for i, r := range c.Routes {
		hash, err := base64.RawURLEncoding.DecodeString(r.CertificateThumbprint)
		if err != nil || len(hash) != 32 || base64.RawURLEncoding.EncodeToString(hash) != r.CertificateThumbprint || certs[r.CertificateThumbprint] {
			return nil, errConfig
		}
		certs[r.CertificateThumbprint] = true
		c.Routes[i].ValidUntil = r.ValidUntil.UTC()
		if r.WorkspaceID <= 0 || !slugPattern.MatchString(r.Workspace) || !appPattern.MatchString(r.ApplicationID) ||
			r.BindingID <= 0 || r.BindingRevision <= 0 || r.SourceID <= 0 || !digest.MatchString(r.DeviceRef) ||
			!r.Dedicated || r.ValidUntil.IsZero() || sources[r.SourceID] || bindings[r.BindingID] || devices[r.DeviceRef] {
			return nil, errConfig
		}
		sources[r.SourceID], bindings[r.BindingID], devices[r.DeviceRef] = true, true, true
	}
	return &Client{dir: dir, file: file, path: path, routes: c.Routes}, nil
}

func (c *Client) Routes() []Route { return slices.Clone(c.routes) }

func (c *Client) Apply(ctx context.Context, route Route, l Lease) (Receipt, error) {
	// A removed or modified mapping cannot renew isolation. Reload only at
	// startup, so a replacement never inherits an existing dispatch.
	current, e := Load(c.path)
	if e != nil || !os.SameFile(current.dir, c.dir) || !os.SameFile(current.file, c.file) ||
		!slices.Equal(current.routes, c.routes) || !slices.Contains(c.routes, route) ||
		l.DeviceRef != route.DeviceRef || !l.valid(time.Now()) || (l.Action == Isolate && l.Until.After(route.ValidUntil)) {
		return Receipt{}, errUnverified
	}
	socket := filepath.Join(filepath.Dir(c.path), "edr.sock")
	info, e := os.Lstat(socket)
	if e != nil || info.Mode()&os.ModeSocket == 0 || !privatefile.OwnerOnly(socket, info) {
		return Receipt{}, errUnverified
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	conn, e := new(net.Dialer).DialContext(ctx, "unix", socket)
	if e != nil {
		return Receipt{}, errUnverified
	}
	defer conn.Close()
	if conn.SetDeadline(deadline) != nil {
		return Receipt{}, errUnverified
	}
	r := bufio.NewReader(conn)
	var caps Capabilities
	if !readFrame(r, &caps) || !caps.supported() || ctx.Err() != nil || !l.valid(time.Now()) || json.NewEncoder(conn).Encode(l) != nil {
		return Receipt{}, errUnverified
	}
	var ack Receipt
	if !readFrame(r, &ack) || !ack.matches(l) || !l.Until.After(time.Now()) {
		return Receipt{}, errUnverified
	}
	return ack, nil
}
