package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/gin-gonic/gin"
)

const agentUnavailableHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>404 - Site Unavailable</title></head>
<body style="font-family:system-ui,-apple-system,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f8fafc;color:#0f172a">
<div style="text-align:center;max-width:420px;padding:24px"><h1 style="margin:0 0 8px;font-size:24px">404</h1><p style="margin:0;color:#475569">This agent site is unavailable or has been disabled.</p></div>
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
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/") {
			c.Writer = &varyHostWriter{ResponseWriter: c.Writer}
		}
		domainCtx := service.ResolveAgentHost(c.Request.Host)
		service.SetAgentDomainContext(c, domainCtx)

		if domainCtx.Kind == service.DomainKindUnavailable || domainCtx.Kind == service.DomainKindUnknown {
			if strings.HasPrefix(path, "/api") || strings.HasPrefix(path, "/v1") || strings.HasPrefix(path, "/pg") || strings.HasPrefix(path, "/mj") {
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
