package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func appRequest(ctx context.Context, c connection, run bool, text string) (*http.Request, error) {
	t := appTypes[c.Kind]
	method, path := "GET", strings.ReplaceAll(t.Read, "{topic}", url.PathEscape(c.Param))
	var body io.Reader
	if run {
		p := builtinPlugins[c.Kind]
		if len(text) > 4000 || p.build == nil {
			return nil, errors.New("该操作不可用或内容太长")
		}
		if t.Param != "" && c.Param == "" {
			return nil, errors.New("先在连接设置中填写" + t.Param)
		}
		action, err := p.build(c.Param, text)
		if err != nil {
			return nil, err
		}
		path = action.path
		if action.payload != nil {
			method = "POST"
			data, err := json.Marshal(action.payload)
			if err != nil {
				return nil, errors.New("无法构建请求")
			}
			body = bytes.NewReader(data)
		}
	}
	address := c.Base + path
	req, e := http.NewRequestWithContext(ctx, method, address, body)
	if e != nil {
		return nil, errors.New("地址格式不正确")
	}
	req = req.WithContext(context.WithValue(req.Context(), appScheme{}, req.URL.Scheme))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if t.Read != "" || run {
		req.Header.Set("Accept", "application/json")
	}
	if c.Secret != "" && (run || t.Read != "") {
		switch t.Auth {
		case "key":
			req.Header.Set("X-API-Key", c.Secret)
		case "bearer":
			if user, pass, basic := strings.Cut(c.Secret, ":"); builtinPlugins[c.Kind].inputs.AllowBasic && basic {
				req.SetBasicAuth(user, pass)
			} else {
				req.Header.Set("Authorization", "Bearer "+c.Secret)
			}
		case "raw":
			req.Header.Set("Authorization", c.Secret)
		case "basic":
			user, password, _ := strings.Cut(c.Secret, ":")
			req.SetBasicAuth(user, password)
		}
	}
	return req, nil
}

func checkApp(ctx context.Context, management int, c connection, run bool, text string) appReport {
	return checkAppProbe(ctx, management, c, run, text, nil)
}
func checkAppProbe(ctx context.Context, management int, c connection, run bool, text string, probe *extensionProbe) (result appReport) {
	start := time.Now()
	result = appReport{At: start.Unix(), State: "error"}
	defer func() { result.Elapsed = time.Since(start).Milliseconds() }()
	if !okApp(c, management) {
		result.Detail = "请检查连接配置"
		return
	}
	req, e := appRequest(ctx, c, run, text)
	if e != nil {
		result.Detail = e.Error()
		return
	}
	if probe != nil {
		if run || c.Secret != "" || !customPluginID.MatchString(c.Kind) || !probe.valid() {
			result.Detail = "检查规则不可用"
			return
		}
		req.URL.Path = strings.TrimRight(req.URL.Path, "/") + probe.Path
		req.URL.RawPath = ""
		if probe.Adapter != "http" {
			req.Header.Set("Accept", "application/json")
		}
	}
	timeout := 6 * time.Second
	if run {
		timeout = 20 * time.Second
	}
	res, e := appClient(management, c.Secret != "" || run || builtinPlugins[c.Kind].sensitive, timeout).Do(req)
	if e != nil {
		result.Detail = "连接失败，请检查服务、地址与证书"
		if run {
			result.Detail = "未能确认结果，重试前请先在工具中核实"
		}
		return
	}
	defer res.Body.Close()
	result.Code = res.StatusCode
	if res.TLS != nil && len(res.TLS.PeerCertificates) > 0 {
		result.Expires = res.TLS.PeerCertificates[0].NotAfter.Unix()
	}
	switch {
	case result.Code == 401 || result.Code == 403:
		result.State = "auth"
		result.Detail = "缺少权限，请检查凭据或登录状态"
		return
	case result.Code >= 300 && result.Code < 400:
		result.State = "redirect"
		result.Detail = "入口发生跳转，请核对最终地址"
		return
	case result.Code < 200 || result.Code >= 300:
		result.Detail = "服务返回 HTTP " + strconv.Itoa(res.StatusCode)
		return
	}
	if run {
		if builtinPlugins[c.Kind].jsonReply {
			prefix, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
			if !json.Valid(prefix) || bytes.HasPrefix(bytes.TrimSpace(prefix), []byte("<")) {
				result.Detail = "响应异常，请在工具中核对执行结果"
				return
			}
		}
		result.State = "ok"
		result.Detail = "请求已送达，请在工具中核对执行结果"
		return
	}
	if probe != nil {
		if probe.Adapter == "http" {
			result.ok("检查通过")
			return
		}
		const maxProbe = 256 << 10
		data, err := io.ReadAll(io.LimitReader(res.Body, maxProbe+1))
		if err != nil || len(data) > maxProbe {
			result.Detail = "检查响应过大或不完整"
			return
		}
		probe.summarize(&result, data)
		return
	}
	if appTypes[c.Kind].Read == "" {
		result.State = "web"
		result.Detail = "网页有响应"
		return
	}
	const limit = 4 << 20
	data, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil || len(data) > limit {
		result.Detail = "响应过大或不完整，请在工具中查看"
		return
	}
	summarize(&result, c.Kind, data)
	return
}

// Never put raw upstream responses, message contents or access tokens in
// the public status cache. Return a small set of approved summary fields.
func summarize(r *appReport, kind string, data []byte) {
	r.State = "error"
	r.Detail = "接口返回内容不匹配，请核对服务版本与基础地址"
	if fn := builtinPlugins[kind].summarize; fn != nil {
		fn(r, data)
	}
}
func (r *appReport) ok(detail string, args ...any) {
	r.State = "ok"
	r.Detail = fmt.Sprintf(detail, args...)
}
func (r *appReport) info(label string, value any) {
	r.Info = append(r.Info, [2]string{label, fmt.Sprint(value)})
}
