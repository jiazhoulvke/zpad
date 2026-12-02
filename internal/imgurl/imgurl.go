// Package imgurl talks to ImgURL's open API: it uploads one picture and
// lists the albums an account keeps.
package imgurl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
)

// BaseURL is ImgURL's site, the address of every open API call.
const BaseURL = "https://www.imgurl.org"

// maxResponseBytes caps what an answer may weigh: an HTML error page or a
// runaway answer should not fill the heap.
const maxResponseBytes = 1 << 20

// Client calls the open API with one account's token.
type Client struct {
	// Token is the open API token, starting with sk-.
	Token string
	// BaseURL replaces ImgURL's site, as a test server does.
	BaseURL string
	// UserAgent names the app in its requests.
	UserAgent string
	// HTTP sends the requests; nil uses the default client.
	HTTP *http.Client
}

// Image is what an upload stores.
type Image struct {
	URL          string `json:"url"`
	ThumbnailURL string `json:"thumbnail_url"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Size         int    `json:"size"`
}

// Album is one album an account keeps.
type Album struct {
	ID   int    `json:"album_id"`
	Name string `json:"name"`
}

// UploadOptions are the optional parameters of an upload.
type UploadOptions struct {
	// AlbumID is the album the picture goes to, 0 for the default one.
	AlbumID int
	// Compress asks ImgURL to compress the picture before storing it: a
	// smaller picture on the host, at some cost in quality.
	Compress bool
}

// Error is an answer the API refused: Msg is the API's own reason, such as
// "invalid.token", and Status the HTTP status it came with, 0 when the
// answer arrived with a 200.
type Error struct {
	Msg    string
	Code   int
	Status int
}

func (e *Error) Error() string {
	if e.Msg != "" {
		return "imgurl: " + e.Msg
	}
	return fmt.Sprintf("imgurl: HTTP %d", e.Status)
}

// Upload stores one picture, in the album and with the options opts names,
// and returns what ImgURL made of it.
func (c Client) Upload(ctx context.Context, filename string, data []byte, opts UploadOptions) (Image, error) {
	if c.Token == "" {
		return Image{}, &Error{Msg: "invalid.token"}
	}
	if filename == "" {
		filename = "image.png"
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return Image{}, err
	}
	if _, err := part.Write(data); err != nil {
		return Image{}, err
	}
	params := map[string]any{}
	if opts.AlbumID > 0 {
		params["album_id"] = opts.AlbumID
	}
	if opts.Compress {
		params["compress"] = true
	}
	if len(params) > 0 {
		encoded, err := json.Marshal(params)
		if err != nil {
			return Image{}, err
		}
		if err := mw.WriteField("params", string(encoded)); err != nil {
			return Image{}, err
		}
	}
	if err := mw.Close(); err != nil {
		return Image{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/api/v3/upload"), &body)
	if err != nil {
		return Image{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	raw, err := c.call(req)
	if err != nil {
		return Image{}, err
	}
	var img Image
	if err := json.Unmarshal(raw, &img); err != nil {
		return Image{}, fmt.Errorf("imgurl: invalid image answer: %w", err)
	}
	if img.URL == "" {
		return Image{}, errors.New("imgurl: answer without a url")
	}
	return img, nil
}

// Albums lists the albums of the account, for the settings dialog to offer
// and the token to be checked with.
func (c Client) Albums(ctx context.Context) ([]Album, error) {
	if c.Token == "" {
		return nil, &Error{Msg: "invalid.token"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint("/api/v3/album_list"), nil)
	if err != nil {
		return nil, err
	}
	raw, err := c.call(req)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Items []Album `json:"items"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("imgurl: invalid album answer: %w", err)
	}
	return payload.Items, nil
}

func (c Client) endpoint(path string) string {
	base := c.BaseURL
	if base == "" {
		base = BaseURL
	}
	return strings.TrimRight(base, "/") + path
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// envelope is every answer's shape: a code, the API's reason, and what the
// call returned.
type envelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// call sends req and returns its data, or the reason the API refused it.
func (c Client) call(req *http.Request) (json.RawMessage, error) {
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	var env envelope
	jsonErr := json.Unmarshal(body, &env)
	if resp.StatusCode != http.StatusOK {
		if jsonErr == nil && env.Msg != "" {
			return nil, &Error{Msg: env.Msg, Code: env.Code, Status: resp.StatusCode}
		}
		return nil, &Error{Msg: "", Status: resp.StatusCode}
	}
	if jsonErr != nil {
		return nil, fmt.Errorf("imgurl: invalid answer: %w", jsonErr)
	}
	if env.Code != http.StatusOK {
		return nil, &Error{Msg: env.Msg, Code: env.Code, Status: resp.StatusCode}
	}
	return env.Data, nil
}
