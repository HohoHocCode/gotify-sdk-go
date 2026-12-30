package gotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"path"
	"strings"
	"time"
)

// Applications lists your applications. Gotify 3 leaves Token empty.
func (c *Client) Applications(ctx context.Context) ([]Application, error) {
	var out []Application
	if err := c.do(ctx, "GET", "/application", nil, nil, &out, AuthClient); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Application{}
	}
	return out, nil
}

// CreateApplication creates an application. The result has its token; this
// is the only time Gotify 3 returns it.
func (c *Client) CreateApplication(ctx context.Context, p ApplicationParams) (*Application, error) {
	var out Application
	if err := c.do(ctx, "POST", "/application", nil, p, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateApplication updates an application. Gotify replaces every field, so a
// zero Description or DefaultPriority resets it. The token is not returned.
func (c *Client) UpdateApplication(ctx context.Context, id int64, p ApplicationParams) (*Application, error) {
	pth, err := idPath("/application/%s", id)
	if err != nil {
		return nil, err
	}
	var out Application
	if err := c.do(ctx, "PUT", pth, nil, p, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteApplication deletes an application and its messages. Needs elevation
// on Gotify 3.
func (c *Client) DeleteApplication(ctx context.Context, id int64) error {
	pth, err := idPath("/application/%s", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "DELETE", pth, nil, nil, nil, AuthElevated)
}

// RotateApplicationToken issues a new token for an application and returns
// it. The old token stops working. Gotify 3+, needs elevation.
func (c *Client) RotateApplicationToken(ctx context.Context, id int64) (string, error) {
	pth, err := idPath("/application/%s/security", id)
	if err != nil {
		return "", err
	}
	var out struct {
		RegenerateToken *struct {
			Token string `json:"token"`
		} `json:"regenerateToken"`
	}
	if err := c.do(ctx, "PUT", pth, nil, map[string]bool{"regenerateToken": true}, &out, AuthElevated); err != nil {
		return "", err
	}
	if out.RegenerateToken == nil || out.RegenerateToken.Token == "" {
		return "", errors.New("gotify: server did not return a new token")
	}
	return out.RegenerateToken.Token, nil
}

var imageTypes = map[string]string{".png": "image/png", ".gif": "image/gif", ".jpg": "image/jpeg", ".jpeg": "image/jpeg"}

// maxImage caps the image read for an upload.
const maxImage = 20 << 20

// UploadApplicationImage sets an application's image. filename must end in
// .png, .jpg, .jpeg or .gif.
func (c *Client) UploadApplicationImage(ctx context.Context, id int64, filename string, image io.Reader) (*Application, error) {
	pth, err := idPath("/application/%s/image", id)
	if err != nil {
		return nil, err
	}
	ct, ok := imageTypes[strings.ToLower(path.Ext(filename))]
	if !ok {
		return nil, errors.New("gotify: filename must end in .png, .jpg, .jpeg or .gif")
	}
	data, err := io.ReadAll(io.LimitReader(image, maxImage+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImage {
		return nil, fmt.Errorf("gotify: image larger than %d bytes", maxImage)
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": path.Base(filename)}))
	h.Set("Content-Type", ct)
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	_, body, err := c.send(ctx, "POST", pth, nil, &b, mw.FormDataContentType(), AuthClient)
	if err != nil {
		return nil, err
	}
	var out Application
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("gotify: POST %s: response is not the expected JSON: %w", pth, err)
	}
	return &out, nil
}

// DeleteApplicationImage resets an application's image to the default.
func (c *Client) DeleteApplicationImage(ctx context.Context, id int64) (*Application, error) {
	pth, err := idPath("/application/%s/image", id)
	if err != nil {
		return nil, err
	}
	var out Application
	if err := c.do(ctx, "DELETE", pth, nil, nil, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// ImageURL returns the absolute URL of an application's image. Images are
// public; no token is needed to fetch them.
func (c *Client) ImageURL(app Application) string {
	return c.baseURL + "/" + strings.TrimLeft(app.Image, "/")
}

// Clients lists your clients. Gotify 3 leaves Token empty.
func (c *Client) Clients(ctx context.Context) ([]ClientInfo, error) {
	var out []ClientInfo
	if err := c.do(ctx, "GET", "/client", nil, nil, &out, AuthClient); err != nil {
		return nil, err
	}
	if out == nil {
		out = []ClientInfo{}
	}
	return out, nil
}

// CreateClient creates a client. The result has its token; this is the only
// time Gotify 3 returns it. With only Basic auth set, this is how you get a
// client token in the first place.
func (c *Client) CreateClient(ctx context.Context, p ClientParams) (*ClientInfo, error) {
	var out ClientInfo
	if err := c.do(ctx, "POST", "/client", nil, p, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateClient renames a client or changes its inactivity expiry. A nil
// ExpiresAfterInactivitySeconds keeps the current expiry. The token is not returned.
func (c *Client) UpdateClient(ctx context.Context, id int64, p ClientParams) (*ClientInfo, error) {
	pth, err := idPath("/client/%s", id)
	if err != nil {
		return nil, err
	}
	var out ClientInfo
	if err := c.do(ctx, "PUT", pth, nil, p, &out, AuthClient); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteClient deletes a client; its token stops working. Needs elevation on Gotify 3.
func (c *Client) DeleteClient(ctx context.Context, id int64) error {
	pth, err := idPath("/client/%s", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "DELETE", pth, nil, nil, nil, AuthElevated)
}

// ElevateClient elevates a client for d (whole seconds, at least one), so its
// token can make the calls that need elevation. Gotify 3+. Needs Basic auth or
// an already elevated client. Any negative d ends the elevation.
func (c *Client) ElevateClient(ctx context.Context, id int64, d time.Duration) error {
	pth, err := idPath("/client/%s/elevate", id)
	if err != nil {
		return err
	}
	secs := int64(d / time.Second)
	if d < 0 {
		secs = -1
	}
	if secs == 0 {
		return errors.New("gotify: elevation duration must be at least one second, or negative to end it")
	}
	return c.do(ctx, "POST", pth, nil, map[string]int64{"durationSeconds": secs}, nil, AuthElevated)
}
