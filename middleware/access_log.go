package middleware

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// RedactedLogValue replaces credentials in logged request targets.
const RedactedLogValue = "REDACTED"

const accessLogTargetKey = "terraria-panel/access-log-target"

// AccessLogger is gin's default access logger with credentials removed from
// the logged request target. WebSocket URLs carry the admin JWT as ?token=
// (browsers cannot set headers on WebSocket requests) and download auth
// accepts the same query token; the stock logger wrote those verbatim to
// stdout, i.e. into the systemd journal. Query values whose name looks like a
// credential are replaced, and a path starting with one of
// secretPathPrefixes keeps only the prefix. The line layout is otherwise the
// same as gin.Logger(). A nil out uses gin.DefaultWriter.
func AccessLogger(out io.Writer, secretPathPrefixes ...string) gin.HandlerFunc {
	prefixes := append([]string(nil), secretPathPrefixes...)
	logger := gin.LoggerWithConfig(gin.LoggerConfig{
		Output: out,
		Formatter: func(param gin.LogFormatterParams) string {
			if target, ok := param.Keys[accessLogTargetKey].(string); ok {
				param.Path = target
			} else {
				param.Path = RedactedLogValue
			}
			return formatAccessLog(param)
		},
	})
	return func(c *gin.Context) {
		// Like gin.Logger, log the target as received: handlers and gin's
		// trailing-slash redirect may rewrite the URL afterwards.
		c.Set(accessLogTargetKey, redactRequestTarget(c.Request.URL.Path, c.Request.URL.RawQuery, prefixes))
		logger(c)
	}
}

// formatAccessLog mirrors gin's defaultLogFormatter (gin v1.9.1).
func formatAccessLog(param gin.LogFormatterParams) string {
	var statusColor, methodColor, resetColor string
	if param.IsOutputColor() {
		statusColor = param.StatusCodeColor()
		methodColor = param.MethodColor()
		resetColor = param.ResetColor()
	}
	if param.Latency > time.Minute {
		param.Latency = param.Latency.Truncate(time.Second)
	}
	return fmt.Sprintf("[GIN] %v |%s %3d %s| %13v | %15s |%s %-7s %s %#v\n%s",
		param.TimeStamp.Format("2006/01/02 - 15:04:05"),
		statusColor, param.StatusCode, resetColor,
		param.Latency,
		param.ClientIP,
		methodColor, param.Method, resetColor,
		param.Path,
		param.ErrorMessage,
	)
}

// Recovery is gin.Recovery() writing through the same redaction. gin dumps the
// request line (including the query string) when it logs a panic in debug mode
// and for every broken pipe. A nil out uses gin.DefaultErrorWriter.
func Recovery(out io.Writer, secretPathPrefixes ...string) gin.HandlerFunc {
	if out == nil {
		out = gin.DefaultErrorWriter
	}
	return gin.RecoveryWithWriter(&requestLineRedactingWriter{
		out:      out,
		prefixes: append([]string(nil), secretPathPrefixes...),
	})
}

// dumpedRequestLine matches the first line of httputil.DumpRequest output.
var dumpedRequestLine = regexp.MustCompile(`(?m)^([A-Z]+ )(\S+)( HTTP/\d+(?:\.\d+)?\r?)$`)

type requestLineRedactingWriter struct {
	out      io.Writer
	prefixes []string
}

func (w *requestLineRedactingWriter) Write(p []byte) (int, error) {
	redacted := dumpedRequestLine.ReplaceAllFunc(p, func(line []byte) []byte {
		parts := dumpedRequestLine.FindSubmatch(line)
		target := redactRawRequestURI(string(parts[2]), w.prefixes)
		return []byte(string(parts[1]) + target + string(parts[3]))
	})
	if _, err := w.out.Write(redacted); err != nil {
		return 0, err
	}
	return len(p), nil
}

// RedactGinDebugOutput wraps gin.DefaultWriter so that gin's debug line for a
// trailing-slash redirect ("[GIN-debug] redirecting request 301: <path> -->
// <url with query>") is redacted like the access log. gin writes that line
// before any middleware runs, and installs run gin in debug mode unless
// ENV=production. Other output passes through unchanged. Calling it again is
// a no-op while the wrapper is installed.
func RedactGinDebugOutput(secretPathPrefixes ...string) {
	if _, installed := gin.DefaultWriter.(*ginDebugRedactingWriter); installed {
		return
	}
	paths := make([]secretPathPattern, 0, len(secretPathPrefixes))
	for _, prefix := range secretPathPrefixes {
		if prefix != "" {
			paths = append(paths, secretPathPattern{
				prefix:  prefix,
				pattern: regexp.MustCompile(regexp.QuoteMeta(prefix) + `[^\s?]+`),
			})
		}
	}
	gin.DefaultWriter = &ginDebugRedactingWriter{out: gin.DefaultWriter, paths: paths}
}

const ginDebugRedirectMarker = "[GIN-debug] redirecting request "

var (
	ginDebugRedirectLine = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(ginDebugRedirectMarker) + `.*$`)
	loggedQueryString    = regexp.MustCompile(`\?\S*`)
)

type secretPathPattern struct {
	prefix  string
	pattern *regexp.Regexp
}

type ginDebugRedactingWriter struct {
	out   io.Writer
	paths []secretPathPattern
}

func (w *ginDebugRedactingWriter) Write(p []byte) (int, error) {
	if !bytes.Contains(p, []byte(ginDebugRedirectMarker)) {
		return w.out.Write(p)
	}
	redacted := ginDebugRedirectLine.ReplaceAllFunc(p, func(line []byte) []byte {
		// Both the old path and the redirect URL may carry a ticket path,
		// and the URL keeps the raw query: redact every occurrence.
		text := string(line)
		for _, path := range w.paths {
			text = path.pattern.ReplaceAllLiteralString(text, path.prefix+RedactedLogValue)
		}
		text = loggedQueryString.ReplaceAllStringFunc(text, func(query string) string {
			return "?" + RedactQueryForLog(query[1:])
		})
		return []byte(text)
	})
	if _, err := w.out.Write(redacted); err != nil {
		return 0, err
	}
	return len(p), nil
}

// redactRawRequestURI redacts a request target as sent on the wire, e.g. an
// http.Request.RequestURI.
func redactRawRequestURI(target string, prefixes []string) string {
	rawPath, rawQuery, hasQuery := strings.Cut(target, "?")
	parsed, err := url.ParseRequestURI(target)
	if err != nil {
		if hasQuery {
			return rawPath + "?" + RedactedLogValue
		}
		return target
	}
	if prefix, ok := secretPathPrefix(parsed.Path, prefixes); ok {
		rawPath = prefix + RedactedLogValue
	}
	if !hasQuery {
		return rawPath
	}
	return rawPath + "?" + RedactQueryForLog(rawQuery)
}

// redactRequestTarget builds the path?query string gin logs, from the
// decoded path and the raw query.
func redactRequestTarget(path, rawQuery string, prefixes []string) string {
	if prefix, ok := secretPathPrefix(path, prefixes); ok {
		path = prefix + RedactedLogValue
	}
	if rawQuery == "" {
		return path
	}
	return path + "?" + RedactQueryForLog(rawQuery)
}

func secretPathPrefix(path string, prefixes []string) (string, bool) {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
			return prefix, true
		}
	}
	return "", false
}

// RedactQueryForLog replaces the values of credential-like parameters in a raw
// query string and keeps everything else byte for byte. Both & and ; count as
// separators so nothing that looks like a pair slips through.
func RedactQueryForLog(rawQuery string) string {
	var builder strings.Builder
	builder.Grow(len(rawQuery))
	start := 0
	for index := 0; index <= len(rawQuery); index++ {
		if index < len(rawQuery) && rawQuery[index] != '&' && rawQuery[index] != ';' {
			continue
		}
		pair := rawQuery[start:index]
		if name, _, hasValue := strings.Cut(pair, "="); hasValue && isCredentialQueryName(name) {
			pair = name + "=" + RedactedLogValue
		}
		builder.WriteString(pair)
		if index < len(rawQuery) {
			builder.WriteByte(rawQuery[index])
		}
		start = index + 1
	}
	return builder.String()
}

var credentialQueryNames = map[string]struct{}{
	"key":           {},
	"jwt":           {},
	"auth":          {},
	"authorization": {},
	"pass":          {},
	"pwd":           {},
	"ticket":        {},
	"sig":           {},
	"signature":     {},
	"session":       {},
	"sessionid":     {},
}

var credentialQueryNameParts = []string{"token", "password", "passwd", "secret", "apikey", "api_key", "api-key"}

// isCredentialQueryName compares names the way the server reads them:
// unescaped and case-insensitively.
func isCredentialQueryName(rawName string) bool {
	name, err := url.QueryUnescape(rawName)
	if err != nil {
		name = rawName
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if _, ok := credentialQueryNames[name]; ok {
		return true
	}
	for _, part := range credentialQueryNameParts {
		if strings.Contains(name, part) {
			return true
		}
	}
	return false
}
