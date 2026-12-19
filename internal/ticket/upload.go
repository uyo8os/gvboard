package ticket

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"gvboard/internal/cache"
	"gvboard/internal/httpx"
	"gvboard/internal/setting"
)

var (
	errImageAddress = errors.New("blocked image address")
	errBadImage     = httpx.Validation("Invalid or unsupported ticket image")
	errLargeImage   = httpx.Validation("Ticket image exceeds the upload limit")
	errImageHost    = &httpx.Error{Status: http.StatusBadGateway, Code: 502, Msg: "Ticket image upload failed, please try again later"}
	imagePath       = regexp.MustCompile(`^/i/[0-9a-f]{32}\.(jpg|png)$`)
	imageClient     = newImageClient()
	// 限制并发读取和外发的文件总量，超过时不排队占用请求内存。
	imageSlots = make(chan struct{}, 8)
)

// 在拨号时检查实际解析出的地址，避免校验和拨号两次解析得到不同 IP。
func checkImageAddress(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	ip := ap.Addr().Unmap()
	if err != nil || ap.Port() != 443 || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return errImageAddress
	}
	for _, network := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16"} {
		if netip.MustParsePrefix(network).Contains(ip) {
			return errImageAddress
		}
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return errImageAddress
	}
	return nil
}

func newImageClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, Control: checkImageAddress}
	return &http.Client{
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    8 * time.Second,
			IdleConnTimeout:        time.Minute,
			MaxResponseHeaderBytes: 32 << 10,
		},
		Timeout:       28 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (m *Module) upload(c *gin.Context) {
	cfg := m.Svc.Settings.TicketImages()
	if !cfg.Enabled {
		httpx.Fail(c, httpx.Forbidden("Ticket image uploads are disabled"))
		return
	}
	userID := uid(c)
	ctx := c.Request.Context()
	db := m.Svc.DB.WithContext(ctx)
	var err error
	if c.Param("id") != "" {
		id, ok := idParam(c)
		if !ok {
			return
		}
		t, findErr := m.Svc.find(ctx, db, id, userID)
		if findErr != nil {
			httpx.Fail(c, findErr)
			return
		}
		err = checkReply(db, t, userID)
	} else {
		err = m.Svc.checkCreate(db, userID)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	select {
	case imageSlots <- struct{}{}:
		defer func() { <-imageSlots }()
	default:
		httpx.Fail(c, errUploadBusy)
		return
	}
	// 固定一分钟窗口，事务保证计数器总有有效期。
	key := m.Svc.Cache.KeyOf(cache.KeyTicketUpload, userID) + ":" + strconv.FormatInt(time.Now().Unix()/60, 10)
	pipe := m.Svc.Cache.TxPipeline()
	hits := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 2*time.Minute)
	if _, err := pipe.Exec(ctx); err != nil {
		httpx.Fail(c, err)
		return
	}
	if hits.Val() > 20 {
		httpx.Fail(c, errUploadBusy)
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, cfg.MaxFileSize+(64<<10))
	data, mime, err := readTicketImage(c.Request, cfg)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	link, err := sendTicketImage(ctx, imageClient, cfg, data, mime)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"url": link})
}

var errUploadBusy = httpx.TooMany("Too many requests, please try again later.")

// 不信任浏览器提供的 MIME 和扩展名。这里只做头部、尺寸和字节限制，完整解码和重编码交给 cpng 的隔离进程。
func readTicketImage(r *http.Request, cfg setting.TicketImageConfig) ([]byte, string, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, "", errBadImage
	}
	part, err := reader.NextRawPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" || part.Header.Get("Content-Transfer-Encoding") != "" {
		return nil, "", errBadImage
	}
	data, err := io.ReadAll(io.LimitReader(part, cfg.MaxFileSize+1))
	var large *http.MaxBytesError
	if errors.As(err, &large) || int64(len(data)) > cfg.MaxFileSize {
		return nil, "", errLargeImage
	}
	if err != nil || len(data) == 0 {
		return nil, "", errBadImage
	}
	if _, err = reader.NextRawPart(); err != io.EOF {
		return nil, "", errBadImage
	}
	info, format, err := image.DecodeConfig(bytes.NewReader(data))
	mime := "image/" + format
	if err != nil || info.Width <= 0 || info.Height <= 0 || info.Width > 8192 || info.Height > 8192 || info.Width*info.Height > 16000000 || !slices.Contains(cfg.AllowedTypes, mime) {
		return nil, "", errBadImage
	}
	return data, mime, nil
}

// httpx.Fail 记录完整错误，只将固定的 errImageHost 提示返回给用户。
// 不记录 URL、原始连接错误或响应正文，避免暴露上传凭据和图片链接。
func imageHostError(reason string) error {
	return fmt.Errorf("cpng %s: %w", reason, errImageHost)
}

func imageConnectionError(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var netErr net.Error
	switch {
	case errors.Is(err, errImageAddress):
		return imageHostError("解析到非公网地址，已阻止连接")
	case errors.Is(err, syscall.ECONNREFUSED):
		return imageHostError("连接被拒绝")
	case errors.Is(err, syscall.ECONNRESET):
		return imageHostError("连接被重置")
	case errors.As(err, &dns):
		return imageHostError("DNS 解析失败")
	case errors.As(err, &cert):
		return imageHostError("TLS 证书校验失败")
	case errors.As(err, &netErr) && netErr.Timeout():
		return imageHostError("连接或上传超时")
	default:
		return imageHostError("连接失败")
	}
}

// cpng 只接收 token 和 image，不转发用户凭据、原文件名或工单内容。
func sendTicketImage(ctx context.Context, client *http.Client, cfg setting.TicketImageConfig, data []byte, mime string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("token", cfg.Token); err != nil {
		return "", errImageHost
	}
	ext := "png"
	if mime == "image/jpeg" {
		ext = "jpg"
	}
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="image"; filename="ticket.` + ext + `"`},
		"Content-Type":        {mime},
	})
	if err != nil {
		return "", errImageHost
	}
	if _, err = part.Write(data); err != nil {
		return "", errImageHost
	}
	if err = w.Close(); err != nil {
		return "", errImageHost
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.APIURL, &buf)
	if err != nil {
		return "", errImageHost
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", imageConnectionError(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusRequestEntityTooLarge:
		return "", errLargeImage
	case http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return "", errBadImage
	case http.StatusTooManyRequests:
		return "", errUploadBusy
	default:
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", imageHostError(fmt.Sprintf("上传接口返回 HTTP %d", resp.StatusCode))
		}
	}
	const maxReply = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	var payload map[string]any
	if err != nil || len(body) > maxReply {
		return "", imageHostError("响应读取失败或超过 64 KiB")
	}
	if json.Unmarshal(body, &payload) != nil {
		return "", imageHostError("响应不是有效的 JSON")
	}
	if payload["result"] != "success" {
		return "", imageHostError("响应中 result 不是 success")
	}
	var field any = payload
	for _, key := range strings.Split(cfg.ResponseField, ".") {
		obj, _ := field.(map[string]any)
		field = obj[key]
	}
	link, _ := field.(string)
	if link == "" {
		return "", imageHostError("未找到图片地址，请检查响应字段（默认 url）")
	}
	return ticketImageLink(req.URL, link)
}

// cpng 返回的是 base_url 加图片路径。未配置时 base_url 默认为本机地址，
// 部分反向代理后端还会返回同域 HTTP。仅取规范的图片路径，始终使用已校验的
// HTTPS 上传站点作为对外地址，不跟随响应中的其他地址或跳转。
func ticketImageLink(api *url.URL, link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || u.User != nil || strings.ContainsAny(link, "?#") || !imagePath.MatchString(u.EscapedPath()) {
		return "", imageHostError("图片 URL 无效，请检查 base_url")
	}
	switch {
	case u.Scheme == "http" && u.Host == "127.0.0.1:1901":
	case u.Scheme == "http" && strings.EqualFold(u.Host, api.Hostname()):
	case setting.ValidImageURL(link) && strings.EqualFold(u.Hostname(), api.Hostname()):
	default:
		return "", imageHostError("图片 URL 域名或协议不符，请检查 base_url")
	}
	return "https://" + api.Host + u.Path, nil
}
