package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	mcpclient "github.com/triageagent-dev/alwayson/internal/mcp/client"
)

// ToolRunner is the in-process tool surface used by chat, voice and reflection.
type ToolRunner interface {
	Specs() []ToolSpec
	Call(ctx context.Context, name string, args map[string]any) (map[string]any, error)
}

// GatewayOptions control which upstream MCP tools are offered and which
// calls are allowed. Write tools are never advertised or invoked.
type GatewayOptions struct {
	// Skip is a set of upstream server names not to expose (the x-ray
	// server is used internally and has write tools).
	Skip []string
	// AllowOwners, if non-empty, is the only GitHub org/user a github
	// server may touch (owner, org, or owner/repo).
	AllowOwners []string
	// KubeContext, if set, is the only Kubernetes context a k8s server
	// may use. A missing context argument is filled in.
	KubeContext string
	Log         zerolog.Logger
}

// Gateway wraps Internal tools and selected read-only tools from upstream
// MCP servers, prefixed as <server>_<tool>.
type Gateway struct {
	inner *Internal
	mcp   *mcpclient.Manager
	opts  GatewayOptions
	log   zerolog.Logger
}

// NewGateway returns a ToolRunner. If mcp is nil, inner is returned as-is.
func NewGateway(inner *Internal, m *mcpclient.Manager, opts GatewayOptions) ToolRunner {
	if m == nil {
		return inner
	}
	return &Gateway{inner: inner, mcp: m, opts: opts, log: opts.Log.With().Str("component", "mcp-gateway").Logger()}
}

func (g *Gateway) skip(server string) bool {
	name := strings.ToLower(strings.TrimSpace(server))
	for _, s := range g.opts.Skip {
		if strings.ToLower(strings.TrimSpace(s)) == name {
			return true
		}
	}
	return false
}

// Specs lists internal tools plus allowed upstream tools.
func (g *Gateway) Specs() []ToolSpec {
	var out []ToolSpec
	if g.inner != nil {
		out = append(out, g.inner.Specs()...)
	}
	if g.mcp == nil {
		return out
	}
	tools, err := g.mcp.ListTools(context.Background(), "")
	if err != nil {
		g.log.Warn().Err(err).Msg("list upstream tools")
		return out
	}
	seen := map[string]bool{}
	for _, s := range out {
		seen[s.Name] = true
	}
	for _, t := range tools {
		if t.Name == "" || g.skip(t.Server) || !AllowReadOnly(t.Name) {
			continue
		}
		name := UpstreamToolName(t.Server, t.Name)
		if seen[name] {
			continue
		}
		seen[name] = true
		desc := t.Description
		if desc == "" {
			desc = t.Name
		}
		desc = fmt.Sprintf("Read-only tool from the %s MCP server. %s", t.Server, desc)
		out = append(out, ToolSpec{Name: name, Description: desc, InputSchema: schemaFromAny(t.InputSchema)})
	}
	return out
}

// Call runs an internal or prefixed upstream tool, applying the read-only
// and scope guards.
func (g *Gateway) Call(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if g.inner != nil {
		for _, s := range g.inner.Specs() {
			if s.Name == name {
				return g.inner.Call(ctx, name, args)
			}
		}
	}
	server, tool, ok := SplitUpstreamToolName(name, g.mcp)
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	if g.skip(server) {
		return nil, fmt.Errorf("tool %q is not exposed", name)
	}
	if !AllowReadOnly(tool) {
		return nil, fmt.Errorf("tool %q is not read-only", name)
	}
	if args == nil {
		args = map[string]any{}
	}
	if isGitHubServer(server) {
		if err := CheckGitHubOwner(args, g.opts.AllowOwners); err != nil {
			return nil, err
		}
	}
	if isK8sServer(server) {
		var err error
		args, err = PinKubeContext(args, g.opts.KubeContext)
		if err != nil {
			return nil, err
		}
	}
	res, err := g.mcp.CallTool(ctx, server, tool, args)
	if err != nil {
		return nil, err
	}
	return mcpResultMap(res)
}

// UpstreamToolName is the name advertised to models: <server>_<tool>.
func UpstreamToolName(server, tool string) string {
	return sanitizeIdent(server) + "_" + sanitizeIdent(tool)
}

// SplitUpstreamToolName recovers the server and original tool name.
func SplitUpstreamToolName(name string, m *mcpclient.Manager) (server, tool string, ok bool) {
	if m == nil || name == "" {
		return "", "", false
	}
	// Prefer the longest connected server prefix to avoid ambiguity.
	best := ""
	for _, s := range m.Servers() {
		prefix := sanitizeIdent(s) + "_"
		if strings.HasPrefix(name, prefix) && len(prefix) > len(best) {
			best = prefix
			server = s
		}
	}
	if best == "" {
		return "", "", false
	}
	tool = name[len(best):]
	if tool == "" {
		return "", "", false
	}
	return server, tool, true
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func isGitHubServer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "github", "gh":
		return true
	default:
		return false
	}
}

func isK8sServer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "k8s", "kubernetes", "kube":
		return true
	default:
		return false
	}
}

// AllowReadOnly reports whether a tool name looks safe to offer as read-only.
// The upstream server should also be started in read-only mode; this is a
// second check so write verbs never reach the model or the server.
func AllowReadOnly(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, "-", "_")
	if n == "" {
		return false
	}
	// Tools that expose or change kubeconfig / credentials.
	if strings.Contains(n, "kubeconfig") || strings.HasPrefix(n, "configuration_") {
		return false
	}
	denyExact := map[string]bool{
		"pods_exec": true, "exec": true, "apply": true, "delete": true, "patch": true,
		"remember": true, "forget": true, "update_code_graph": true, "close_issue": true,
	}
	if denyExact[n] {
		return false
	}
	for _, p := range []string{
		"create_", "update_", "delete_", "put_", "patch_", "apply_", "write_",
		"edit_", "set_", "remove_", "destroy_", "add_", "post_", "insert_",
		"merge_", "close_", "push_", "approve_", "assign_", "transfer_",
		"fork_", "upload_", "cancel_", "rerun_", "dispatch_", "lock_",
		"unlock_", "install_", "uninstall_", "run_", "exec_", "attach_",
		"scale_", "drain_", "cordon_", "evict_", "replace_", "request_",
		"star_", "unstar_", "follow_", "unfollow_", "react_",
	} {
		if strings.HasPrefix(n, p) {
			return false
		}
	}
	for _, s := range []string{"_create", "_update", "_delete", "_write", "_apply", "_exec", "_patch", "_destroy"} {
		if strings.HasSuffix(n, s) {
			return false
		}
	}
	return true
}

// CheckGitHubOwner rejects a call that names an owner/org outside allow.
// Calls with no owner, org, or owner/repo field are allowed (the tool may
// still be org-scoped by the token).
func CheckGitHubOwner(args map[string]any, allow []string) error {
	if len(allow) == 0 {
		return nil
	}
	allowed := map[string]bool{}
	for _, a := range allow {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" {
			allowed[a] = true
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	check := func(owner string) error {
		owner = strings.ToLower(strings.TrimSpace(owner))
		if owner == "" {
			return nil
		}
		if !allowed[owner] {
			return fmt.Errorf("github owner %q is not allowed (limited to %s)", owner, strings.Join(allow, ", "))
		}
		return nil
	}
	for _, key := range []string{"owner", "org", "organisation", "organization"} {
		if v, ok := stringArg(args, key); ok {
			if err := check(v); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{"repo", "repository", "full_name"} {
		if v, ok := stringArg(args, key); ok {
			if owner, rest, found := strings.Cut(v, "/"); found && rest != "" {
				if err := check(owner); err != nil {
					return err
				}
			}
		}
	}
	for _, key := range []string{"url", "html_url", "clone_url"} {
		if v, ok := stringArg(args, key); ok {
			if owner := githubOwnerFromURL(v); owner != "" {
				if err := check(owner); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// PinKubeContext fills or checks the context argument for a k8s tool.
func PinKubeContext(args map[string]any, want string) (map[string]any, error) {
	want = strings.TrimSpace(want)
	if want == "" {
		return args, nil
	}
	got, ok := stringArg(args, "context")
	got = strings.TrimSpace(got)
	if ok && got != "" && got != want {
		return args, fmt.Errorf("kubernetes context %q is not allowed (pinned to %s)", got, want)
	}
	out := args
	if _, exists := args["context"]; !exists || got == "" {
		out = cloneArgs(args)
		out["context"] = want
	}
	return out, nil
}

func stringArg(args map[string]any, key string) (string, bool) {
	if args == nil {
		return "", false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func cloneArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	return out
}

func githubOwnerFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Host)
	if host != "github.com" && host != "www.github.com" && !strings.HasSuffix(host, ".github.com") {
		// also accept github.com without scheme
		if !strings.Contains(strings.ToLower(raw), "github.com/") {
			return ""
		}
		u, err = url.Parse("https://" + strings.TrimPrefix(raw, "https://"))
		if err != nil {
			return ""
		}
		host = strings.ToLower(u.Host)
		if host != "github.com" && host != "www.github.com" {
			return ""
		}
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	return parts[0]
}

func schemaFromAny(v any) *jsonschema.Schema {
	if v == nil {
		return nil
	}
	if s, ok := v.(*jsonschema.Schema); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return &s
}

func mcpResultMap(res *mcp.CallToolResult) (map[string]any, error) {
	if res == nil {
		return map[string]any{}, nil
	}
	out := map[string]any{}
	if res.IsError {
		out["error"] = "upstream tool returned an error"
	}
	if res.StructuredContent != nil {
		switch v := res.StructuredContent.(type) {
		case map[string]any:
			for k, val := range v {
				out[k] = val
			}
			return out, nil
		default:
			out["result"] = v
		}
	}
	if len(res.Content) > 0 {
		var parts []any
		for _, c := range res.Content {
			b, err := json.Marshal(c)
			if err != nil {
				continue
			}
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				parts = append(parts, m)
			} else {
				parts = append(parts, json.RawMessage(b))
			}
		}
		if _, ok := out["result"]; !ok && len(parts) == 1 {
			out["content"] = parts[0]
		} else if len(parts) > 0 {
			out["content"] = parts
		}
	}
	return out, nil
}
