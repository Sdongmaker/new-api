package middleware

import (
	"net/http"
	"path"
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

const agentUnavailableHTML = `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>404 - 站点暂不可用 / Site Unavailable</title></head>
<body style="font-family:system-ui,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'PingFang SC','Microsoft YaHei',sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f8fafc;color:#0f172a">
<div style="text-align:center;max-width:460px;padding:32px 24px">
<h1 style="margin:0 0 8px;font-size:32px;font-weight:700;letter-spacing:-0.02em">404</h1>
<p style="margin:0 0 16px;font-size:16px;font-weight:600;color:#1e293b">站点暂不可用 · Site Unavailable</p>
<p style="margin:0 0 10px;font-size:14px;line-height:1.6;color:#475569">该站点暂不可用或网址有误，请检查链接拼写或联系向您提供链接的服务方确认。</p>
<p style="margin:0;font-size:13px;line-height:1.6;color:#64748b">This site is currently unavailable or does not exist. Please check the URL or contact your service provider.</p>
</div>
</body>
</html>`

// varyHostWriter ensures "Host" is present in the Vary response header before
// headers are written, preserving symmetry across primary and agent /api/ routes
// even when downstream handlers overwrite Vary with "Accept-Encoding".
type varyHostWriter struct {
	gin.ResponseWriter
	applied bool
}

func (w *varyHostWriter) ensureVaryHost() {
	if w.applied {
		return
	}
	w.applied = true
	hdr := w.Header()
	existing := hdr.Values("Vary")
	for _, val := range existing {
		for token := range strings.SplitSeq(val, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Host") {
				return
			}
		}
	}
	if len(existing) == 0 {
		hdr.Set("Vary", "Host")
		return
	}
	hdr.Set("Vary", strings.Join(existing, ", ")+", Host")
}

func (w *varyHostWriter) WriteHeader(code int) {
	w.ensureVaryHost()
	w.ResponseWriter.WriteHeader(code)
}

func (w *varyHostWriter) WriteHeaderNow() {
	w.ensureVaryHost()
	w.ResponseWriter.WriteHeaderNow()
}

func (w *varyHostWriter) Write(b []byte) (int, error) {
	w.ensureVaryHost()
	return w.ResponseWriter.Write(b)
}

func (w *varyHostWriter) WriteString(s string) (int, error) {
	w.ensureVaryHost()
	return w.ResponseWriter.WriteString(s)
}

// AgentDomainResolver resolves the incoming Host into primary or agent subdomain
// context. Unregistered, disabled, or unknown hosts never fall back to the
// primary site and immediately return 404.
func AgentDomainResolver() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !agent_setting.IsEnabled() {
			c.Next()
			return
		}
		reqPath := c.Request.URL.Path
		cleanPath := path.Clean(reqPath)
		if !strings.Contains(reqPath, "..") && (cleanPath == "/api/internal/bot" || strings.HasPrefix(cleanPath, "/api/internal/bot/")) {
			c.Next()
			return
		}
		if strings.HasPrefix(reqPath, "/api/") {
			c.Writer = &varyHostWriter{ResponseWriter: c.Writer}
		}
		domainCtx := service.ResolveAgentHost(c.Request.Host)
		service.SetAgentDomainContext(c, domainCtx)

		if domainCtx.Kind == service.DomainKindUnavailable || domainCtx.Kind == service.DomainKindUnknown {
			if strings.HasPrefix(reqPath, "/api") || strings.HasPrefix(reqPath, "/v1") || strings.HasPrefix(reqPath, "/pg") || strings.HasPrefix(reqPath, "/mj") {
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
					"success": false,
					"code":    "AGENT_SITE_UNAVAILABLE",
					"message": "Agent site is unavailable",
				})
				return
			}
			c.Data(http.StatusNotFound, "text/html; charset=utf-8", []byte(agentUnavailableHTML))
			c.Abort()
			return
		}
		c.Next()
	}
}
