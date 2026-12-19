package ticket

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go.uber.org/zap"

	"gvboard/internal/config"
	"gvboard/internal/server"
	"gvboard/internal/setting"
	"gvboard/internal/testutil"
)

type imageTransport func(*http.Request) (*http.Response, error)

func (f imageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const testImageURL = "https://img.example.com/i/58ab9d91f3b44f048da67783f1ac3012.png"

func TestImageAddress(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.1:443", "169.254.169.254:443", "100.64.0.1:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "[64:ff9b::a00:1]:443", "8.8.8.8:80"} {
		if checkImageAddress("tcp", addr, nil) == nil {
			t.Errorf("unexpected target %s", addr)
		}
	}
	for _, addr := range []string{"8.8.8.8:443", "[2001:4860:4860::8888]:443"} {
		if checkImageAddress("tcp", addr, nil) != nil {
			t.Errorf("blocked %s", addr)
		}
	}
}

func TestImageResponse(t *testing.T) {
	cfg := setting.NewStatic(map[string]any{"ticket_image_upload_api_url": "https://img.example.com/api/upload", "ticket_image_upload_response_field": "data.url"}).TicketImages()
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"result":"success","data":{"url":"` + testImageURL + `"}}`, true},
		{200, `{"result":"error","message":"secret","data":{"url":"` + testImageURL + `"}}`, false},
		{200, `{"result":"success","data":{"url":"https://bad.example/i/58ab9d91f3b44f048da67783f1ac3012.png"}}`, false},
		{200, `{"result":"success","data":{"url":"javascript:bad"}}`, false},
		{200, `{"result":"success","data":{"url":"https://img.example.com/admin"}}`, false},
		{200, strings.Repeat(" ", 65536) + `{}`, false},
		{307, "", false}, {401, "secret", false}, {413, "", false}, {422, "", false}, {429, "", false},
	} {
		cl := newImageClient()
		calls := 0
		cl.Transport = imageTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://other.example.com"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		got, err := sendTicketImage(context.Background(), cl, cfg, []byte("test"), "image/png")
		if (err == nil) != tc.ok || (tc.ok && got != testImageURL) || calls != 1 || strings.Contains(fmt.Sprint(err), "secret") {
			t.Fatalf("status=%d got=%s err=%v calls=%d", tc.status, got, err, calls)
		}
	}
}

func TestCpngUploadURLs(t *testing.T) {
	cfg := setting.NewStatic(map[string]any{"ticket_image_upload_api_url": "https://img.example.com/api/upload"}).TicketImages()
	for _, tc := range []struct {
		origin, ext, mime string
		status            int
	}{
		{"http://127.0.0.1:1901", "png", "image/png", 200},
		{"http://127.0.0.1:1901", "jpg", "image/jpeg", 200},
		{"http://img.example.com", "jpg", "image/jpeg", 200},
		{"https://img.example.com", "png", "image/png", 201},
	} {
		path := "/i/58ab9d91f3b44f048da67783f1ac3012." + tc.ext
		client := &http.Client{Transport: imageTransport(func(*http.Request) (*http.Response, error) {
			body := `{"result":"success","url":"` + tc.origin + path + `"}`
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		link, err := sendTicketImage(context.Background(), client, cfg, []byte("test"), tc.mime)
		if err != nil || link != "https://img.example.com"+path {
			t.Fatalf("cpng %s got %q err=%v", tc.origin, link, err)
		}
	}
}

func TestCpngConnectionErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{errImageAddress, "非公网"},
		{&net.DNSError{Name: "img.example.com"}, "DNS"},
		{&tls.CertificateVerificationError{Err: errors.New("private-certificate")}, "TLS"},
		{context.DeadlineExceeded, "超时"},
	} {
		err := imageConnectionError(&url.Error{Op: "Post", URL: "https://img.example.com/api/upload", Err: tc.err})
		if !errors.Is(err, errImageHost) || !strings.Contains(err.Error(), tc.reason) || strings.Contains(err.Error(), "img.example.com") || strings.Contains(err.Error(), "private-certificate") {
			t.Errorf("want %s, got %v", tc.reason, err)
		}
	}
}

func TestCpngDiagnostics(t *testing.T) {
	cfg := setting.NewStatic(map[string]any{"ticket_image_upload_api_url": "https://img.example.com/api/upload", "ticket_image_upload_token": "private-token"}).TicketImages()
	for _, tc := range []struct {
		status       int
		body, reason string
	}{
		{401, "private-token", "401"},
		{403, "private-token", "403"},
		{503, "private-token", "503"},
		{200, "private-token", "JSON"},
		{200, `{"result":"success","url":"https://other.example/i/58ab9d91f3b44f048da67783f1ac3012.jpg"}`, "base_url"},
		{200, `{"result":"success","url":"http://127.0.0.1:1901/i/58ab9d91f3b44f048da67783f1ac3012.png?private-token"}`, "URL"},
		{200, `{"result":"success","url":"http://127.0.0.1:1901/admin"}`, "URL"},
		{200, `{"result":"success","url":"http://127.0.0.1:1901.evil.example/i/58ab9d91f3b44f048da67783f1ac3012.jpg"}`, "URL"},
		{200, `{"result":"success","data":{"url":"private-token"}}`, "响应字段"},
		{0, "", "连接"},
	} {
		client := &http.Client{Transport: imageTransport(func(*http.Request) (*http.Response, error) {
			if tc.status == 0 {
				return nil, errors.New("private-token")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		_, err := sendTicketImage(context.Background(), client, cfg, []byte("test"), "image/png")
		if !errors.Is(err, errImageHost) || !strings.Contains(err.Error(), tc.reason) || strings.Contains(err.Error(), "private-token") || strings.Contains(err.Error(), "img.example.com") {
			t.Errorf("want %s, got %v", tc.reason, err)
		}
	}
}

func TestTicketUpload(t *testing.T) {
	for _, driver := range testutil.Drivers() {
		t.Run(driver, func(t *testing.T) {
			e := newEnv(t, driver)
			ctx := context.Background()
			user, _ := e.user(t)
			other, _ := e.user(t)
			token, err := e.auth.Issue(ctx, user.ID, "", "")
			if err != nil {
				t.Fatal(err)
			}
			otherToken, err := e.auth.Issue(ctx, other.ID, "", "")
			if err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{Server: config.ServerConfig{Mode: config.ModeAll, MaxBodyBytes: 8 << 20}, API: config.APIConfig{Prefix: "/api/t1"}}
			r, err := server.NewRouter(cfg, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			r.Mount(&Module{Svc: e.Service, Auth: e.auth})
			var pngData, jpegData bytes.Buffer
			img := image.NewRGBA(image.Rect(0, 0, 2, 2))
			if err := png.Encode(&pngData, img); err != nil {
				t.Fatal(err)
			}
			if err := jpeg.Encode(&jpegData, img, nil); err != nil {
				t.Fatal(err)
			}
			old := imageClient
			imageClient = newImageClient()
			t.Cleanup(func() { imageClient = old })
			calls := 0
			imageClient.Transport = imageTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://img.example.com/api/upload" || req.Method != "POST" || req.Header.Get("Authorization") != "" || req.Header.Get("Accept") != "application/json" {
					t.Fatal("cpng request")
				}
				if err := req.ParseMultipartForm(1 << 20); err != nil {
					t.Fatal(err)
				}
				f, fh, err := req.FormFile("image")
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				data, err := io.ReadAll(f)
				if err != nil || len(req.MultipartForm.File) != 1 || len(req.MultipartForm.Value) != 1 || req.FormValue("token") != "fake-upload-secret" {
					t.Fatal("unexpected fields")
				}
				if !(bytes.Equal(data, pngData.Bytes()) && fh.Filename == "ticket.png" && fh.Header.Get("Content-Type") == "image/png") && !(bytes.Equal(data, jpegData.Bytes()) && fh.Filename == "ticket.jpg" && fh.Header.Get("Content-Type") == "image/jpeg") {
					t.Fatal("unexpected file")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"result":"success","message":"not forwarded","url":"` + testImageURL + `"}`))}, nil
			})
			post := func(path, tok string, want int, files ...[]byte) {
				t.Helper()
				var b bytes.Buffer
				w := multipart.NewWriter(&b)
				for _, data := range files {
					part, _ := w.CreateFormFile("file", "private.png")
					_, _ = part.Write(data)
				}
				_ = w.Close()
				req := httptest.NewRequest("POST", "/api/t1/user/tickets"+path+"/upload", &b)
				req.Header.Set("Content-Type", w.FormDataContentType())
				req.Header.Set("Authorization", tok)
				rec := httptest.NewRecorder()
				r.Engine.ServeHTTP(rec, req)
				body := rec.Body.String()
				if want == 502 && (strings.Contains(body, "cpng") || strings.Contains(body, "401")) {
					t.Fatalf("图床内部错误泄露给用户: %s", body)
				}
				if rec.Code != want || strings.Contains(body, "fake-upload-secret") || strings.Contains(body, "not forwarded") || (want == 200 && !strings.Contains(body, testImageURL)) {
					t.Fatalf("want %d got %d %s", want, rec.Code, body)
				}
			}
			pngBytes := pngData.Bytes()
			post("", "", 401, pngBytes)
			post("", token, 403, pngBytes)
			e.set(t, map[string]any{"ticket_image_upload_enable": 1, "ticket_image_upload_api_url": "https://img.example.com/api/upload", "ticket_image_upload_token": "fake-upload-secret", "ticket_image_upload_allowed_types": []string{"image/png"}, "ticket_image_upload_max_file_size": 1024})
			post("", token, 422, []byte("not an image"))
			post("", token, 422, make([]byte, 1025))
			post("", token, 422, jpegData.Bytes())
			post("", token, 422, pngBytes, pngBytes)
			post("", token, 200, pngBytes)
			e.set(t, map[string]any{"ticket_status": 1})
			post("", token, 400, pngBytes)
			e.set(t, map[string]any{"ticket_status": 0, "ticket_image_upload_allowed_types": []string{}})
			tk, err := e.Create(ctx, user.ID, CreateInput{Subject: "test", Message: "test", Level: ptr(1)}, "")
			if err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("/%d", tk.ID)
			post("", token, 400, pngBytes)
			post(path, otherToken, 404, pngBytes)
			post(path, token, 400, pngBytes)
			if err := e.ReplyByAdmin(ctx, other.ID, tk.ID, "reply"); err != nil {
				t.Fatal(err)
			}
			post(path, token, 200, jpegData.Bytes())
			if err := e.Close(ctx, user.ID, tk.ID); err != nil {
				t.Fatal(err)
			}
			post(path, token, 400, pngBytes)
			imageClient.Transport = imageTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("fake-upload-secret"))}, nil
			})
			post("", token, 502, pngBytes)
			if calls != 2 {
				t.Fatalf("unexpected upstream calls %d", calls)
			}
		})
	}
}
