package imgurl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUpload(t *testing.T) {
	var gotAuth, gotAlbum, gotName string
	var gotData []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v3/upload" {
			t.Errorf("asked %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("form: %v", err)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("file: %v", err)
			return
		}
		defer file.Close()
		gotName = header.Filename
		gotData, _ = io.ReadAll(file)
		gotAlbum = r.FormValue("params")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"code":200,"msg":"success","data":{"url":"https://img.example/a.png","width":10,"height":8,"size":42}}`)
	}))
	defer srv.Close()

	c := Client{Token: "sk-test", BaseURL: srv.URL, UserAgent: "ZPad/test"}
	img, err := c.Upload(context.Background(), "shot.png", []byte("PNG"), UploadOptions{AlbumID: 7})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if img.URL != "https://img.example/a.png" || img.Width != 10 || img.Height != 8 {
		t.Fatalf("image %+v", img)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("authorization %q", gotAuth)
	}
	if gotName != "shot.png" || string(gotData) != "PNG" {
		t.Errorf("sent %q of %q", gotName, gotData)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(gotAlbum), &params); err != nil || params["album_id"] != float64(7) {
		t.Errorf("params %q", gotAlbum)
	}
	if _, ok := params["compress"]; ok {
		t.Errorf("params %q carry a compression flag it did not ask for", gotAlbum)
	}
}

func TestUploadDefaultAlbumSendsNoParams(t *testing.T) {
	var params string
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		r.ParseMultipartForm(1 << 20)
		params = r.FormValue("params")
		io.WriteString(w, `{"code":200,"msg":"success","data":{"url":"https://img.example/a.png"}}`)
	}))
	defer srv.Close()

	if _, err := (Client{Token: "sk-test", BaseURL: srv.URL}).
		Upload(context.Background(), "a.png", []byte("x"), UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if !called || params != "" {
		t.Fatalf("called=%v params=%q", called, params)
	}
}

func TestUploadCompresses(t *testing.T) {
	var params string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseMultipartForm(1 << 20)
		params = r.FormValue("params")
		io.WriteString(w, `{"code":200,"msg":"success","data":{"url":"https://img.example/a.png"}}`)
	}))
	defer srv.Close()

	_, err := (Client{Token: "sk-test", BaseURL: srv.URL}).
		Upload(context.Background(), "a.png", []byte("x"), UploadOptions{Compress: true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(params), &got); err != nil {
		t.Fatalf("params %q: %v", params, err)
	}
	if got["compress"] != true {
		t.Errorf("params %q do not ask for compression", params)
	}
	if _, ok := got["album_id"]; ok {
		t.Errorf("params %q name an album no one chose", params)
	}
}

func TestUploadReportsTheAPIsReason(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantMsg string
	}{
		{"refused with 200", http.StatusOK, `{"code":-1000,"msg":"invalid.token","data":null}`, "invalid.token"},
		{"too frequent", http.StatusTooManyRequests, `{"code":-1,"msg":"upload.too.frequent","data":null}`, "upload.too.frequent"},
		{"html error page", http.StatusBadGateway, `<html>down</html>`, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		_, err := (Client{Token: "sk-test", BaseURL: srv.URL}).
			Upload(context.Background(), "a.png", []byte("x"), UploadOptions{})
		srv.Close()
		var api *Error
		if !errors.As(err, &api) {
			t.Fatalf("%s: error %v is not the API's", tc.name, err)
		}
		if api.Msg != tc.wantMsg {
			t.Errorf("%s: msg %q, want %q", tc.name, api.Msg, tc.wantMsg)
		}
		if tc.status != http.StatusOK && api.Status != tc.status {
			t.Errorf("%s: status %d, want %d", tc.name, api.Status, tc.status)
		}
	}
}

func TestUploadRejectsAnAnswerWithoutAURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"msg":"success","data":{}}`)
	}))
	defer srv.Close()
	if _, err := (Client{Token: "sk-test", BaseURL: srv.URL}).
		Upload(context.Background(), "a.png", []byte("x"), UploadOptions{}); err == nil {
		t.Fatal("an answer without a url was taken")
	}
}

func TestAlbums(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v3/album_list" {
			t.Errorf("asked %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		io.WriteString(w, `{"code":200,"msg":"success","data":{"items":[{"album_id":1,"name":"Notes"},{"album_id":2,"name":"Shots"}]}}`)
	}))
	defer srv.Close()

	albums, err := (Client{Token: "sk-test", BaseURL: srv.URL}).Albums(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 2 || albums[0].ID != 1 || albums[1].Name != "Shots" {
		t.Fatalf("albums %+v", albums)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("authorization %q", gotAuth)
	}
}

func TestAlbumsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":-1000,"msg":"invalid.token","data":null}`)
	}))
	defer srv.Close()
	_, err := (Client{Token: "bad", BaseURL: srv.URL}).Albums(context.Background())
	var api *Error
	if !errors.As(err, &api) || api.Msg != "invalid.token" {
		t.Fatalf("error %v, want invalid.token", err)
	}
}

func TestTimeoutReachesTheCaller(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-done
	}))
	defer srv.Close()
	defer close(done)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := (Client{Token: "sk-test", BaseURL: srv.URL}).
		Upload(ctx, "a.png", []byte("x"), UploadOptions{})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("error %v, want the deadline", err)
	}
}
