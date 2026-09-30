package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/gofiber/fiber/v3"
)

// ---------------------------------------------------------------------------
// MCP services (DSN_40 §6)
// ---------------------------------------------------------------------------

var mcpNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

type mcpServiceDTO struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Transport         string   `json:"transport"`
	Command           string   `json:"command"`
	Args              []string `json:"args"`
	URL               string   `json:"url"`
	EnvConfigured     bool     `json:"env_configured"`
	HeadersConfigured bool     `json:"headers_configured"`
	Enabled           bool     `json:"enabled"`
	UsedByCount       int      `json:"used_by_count"`
	CreatedAt         string   `json:"created_at"`
}

func toMcpServiceDTO(row *repository.McpServiceRow, usedBy int) mcpServiceDTO {
	var args []string
	_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
	return mcpServiceDTO{
		ID: row.ID, Name: row.Name, Transport: row.Transport,
		Command: row.Command, Args: args, URL: row.URL,
		EnvConfigured:     row.EnvBlob != "",
		HeadersConfigured: row.HeadersBlob != "",
		Enabled:           row.Enabled,
		UsedByCount:       usedBy,
		CreatedAt:         row.CreatedAt.Format("2006-01-02T15:04:05Z"),
	}
}

type mcpServicePayload struct {
	Name          *string           `json:"name,omitempty"`
	Transport     *string           `json:"transport,omitempty"`
	Command       *string           `json:"command,omitempty"`
	Args          *[]string         `json:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	URL           *string           `json:"url,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Enabled       *bool             `json:"enabled,omitempty"`
	RemoveEnv     []string          `json:"remove_env,omitempty"`
	RemoveHeaders []string          `json:"remove_headers,omitempty"`
}

// validateMcpShape checks name/transport/endpoint consistency. transport,
// command, url may be "" during PATCH partial application — pass the FINAL
// values after merging.
func validateMcpShape(name, transport, command, urlStr string) error {
	if !mcpNameRe.MatchString(name) || len(name) > 64 {
		return fmt.Errorf("服务名只能包含小写字母、数字与连字符（≤64 字符）")
	}
	switch transport {
	case "stdio":
		if command == "" {
			return fmt.Errorf("stdio 服务必须配置命令")
		}
	case "sse", "http":
		u, err := url.Parse(urlStr)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("服务地址必须是合法的 http(s) URL")
		}
		if u.User != nil {
			return fmt.Errorf("URL 不能携带用户名密码，请改用请求头")
		}
	default:
		return fmt.Errorf("transport 必须是 stdio / sse / http")
	}
	return nil
}

// ListMcpServices returns the corp's MCP services with usage counts.
func (h *Handler) ListMcpServices(c fiber.Ctx) error {
	ctx := c.Context()
	rows, err := h.eng.McpServiceRepo.ListByCorpID(ctx, h.eng.CorpID(), false)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	usage, err := h.eng.CountMcpServiceUsage(ctx)
	if err != nil {
		h.logger.Warn("count mcp usage failed", "error", err)
		usage = map[string]int{}
	}
	out := make([]mcpServiceDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, toMcpServiceDTO(r, usage[r.Name]))
	}
	return c.JSON(fiber.Map{"services": out})
}

// CreateMcpService registers a new MCP service, then reboots agents whose
// effective set just grew (allow-all agents).
func (h *Handler) CreateMcpService(c fiber.Ctx) error {
	ctx := c.Context()
	var req mcpServicePayload
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	name := strOr(req.Name, "")
	transport := strOr(req.Transport, "")
	command := strOr(req.Command, "")
	urlStr := strOr(req.URL, "")
	if req.Name == nil || req.Transport == nil {
		return fiber.NewError(fiber.StatusBadRequest, "name 与 transport 必填")
	}
	if err := validateMcpShape(name, transport, command, urlStr); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	codec := engine.NewMcpSecretsCodec(h.eng.EncryptionKeyRepo)
	envBlob, err := codec.EncryptBlob(ctx, req.Env)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "env 加密失败")
	}
	headersBlob, err := codec.EncryptBlob(ctx, req.Headers)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "headers 加密失败")
	}

	argsJSON := "[]"
	if req.Args != nil {
		raw, _ := json.Marshal(*req.Args)
		argsJSON = string(raw)
	}
	row := &repository.McpServiceRow{
		CorpID: h.eng.CorpID(), Name: name, Transport: transport,
		Command: command, ArgsJSON: argsJSON, EnvBlob: envBlob,
		URL: urlStr, HeadersBlob: headersBlob, Enabled: req.Enabled == nil || *req.Enabled,
	}
	if err := h.eng.McpServiceRepo.Create(ctx, row); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf("服务名 %q 已存在", name))
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	h.rebootMcpAffected(context.Background(), row.Name, row.Enabled)
	return c.Status(fiber.StatusCreated).JSON(toMcpServiceDTO(row, 0))
}

// UpdateMcpService partially updates a service. env/headers use merge
// semantics: provided keys are added/updated, remove_env/remove_headers
// delete explicitly; unmentioned keys survive. Endpoint fields replace.
func (h *Handler) UpdateMcpService(c fiber.Ctx) error {
	ctx := c.Context()
	row, err := h.eng.McpServiceRepo.GetByID(ctx, c.Params("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "服务不存在")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	var req mcpServicePayload
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if req.Name != nil {
		row.Name = *req.Name
	}
	if req.Transport != nil {
		row.Transport = *req.Transport
	}
	if req.Command != nil {
		row.Command = *req.Command
	}
	if req.URL != nil {
		row.URL = *req.URL
	}
	if req.Args != nil {
		raw, _ := json.Marshal(*req.Args)
		row.ArgsJSON = string(raw)
	}
	if req.Enabled != nil {
		row.Enabled = *req.Enabled
	}

	codec := engine.NewMcpSecretsCodec(h.eng.EncryptionKeyRepo)
	if req.Env != nil || req.RemoveEnv != nil {
		merged := codec.DecryptBlob(row.EnvBlob)
		if merged == nil {
			merged = map[string]string{}
		}
		for k, v := range req.Env {
			merged[k] = v
		}
		for _, k := range req.RemoveEnv {
			delete(merged, k)
		}
		blob, err := codec.EncryptBlob(ctx, merged)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "env 加密失败")
		}
		row.EnvBlob = blob
	}
	if req.Headers != nil || req.RemoveHeaders != nil {
		merged := codec.DecryptBlob(row.HeadersBlob)
		if merged == nil {
			merged = map[string]string{}
		}
		for k, v := range req.Headers {
			merged[k] = v
		}
		for _, k := range req.RemoveHeaders {
			delete(merged, k)
		}
		blob, err := codec.EncryptBlob(ctx, merged)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "headers 加密失败")
		}
		row.HeadersBlob = blob
	}

	if err := validateMcpShape(row.Name, row.Transport, row.Command, row.URL); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if err := h.eng.McpServiceRepo.Update(ctx, row); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf("服务名 %q 已存在", row.Name))
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	h.rebootMcpAffected(context.Background(), row.Name, row.Enabled)
	usage, _ := h.eng.CountMcpServiceUsage(ctx)
	return c.JSON(toMcpServiceDTO(row, usage[row.Name]))
}

// DeleteMcpService removes the service, prunes whitelist references, and
// reboots agents that were using it.
func (h *Handler) DeleteMcpService(c fiber.Ctx) error {
	ctx := c.Context()
	row, err := h.eng.McpServiceRepo.GetByID(ctx, c.Params("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "服务不存在")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	// Reboot BEFORE pruning: affected = allow-all agents (pass enabled=true)
	// plus whitelisted ones, computed against pre-delete state.
	h.rebootMcpAffected(context.Background(), row.Name, true)
	h.eng.PruneMcpServiceFromAgents(ctx, row.Name)
	if err := h.eng.McpServiceRepo.Delete(ctx, row.ID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

// TestMcpService probes a service's connectivity (initialize handshake).
// Always 200 — the body's ok flag carries the verdict.
func (h *Handler) TestMcpService(c fiber.Ctx) error {
	ctx := c.Context()
	row, err := h.eng.McpServiceRepo.GetByID(ctx, c.Params("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "服务不存在")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	codec := engine.NewMcpSecretsCodec(h.eng.EncryptionKeyRepo)
	var args []string
	_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
	res := mcp.ProbeService(c.Context(), row.Transport, row.Command, args,
		codec.DecryptBlob(row.EnvBlob), row.URL, codec.DecryptBlob(row.HeadersBlob))
	return c.JSON(fiber.Map{"ok": res.OK, "message": res.Message})
}

// rebootMcpAffected reboots agents whose effective MCP set includes the
// service; failures only log. Uses a detached context so in-flight reboots
// survive the response.
func (h *Handler) rebootMcpAffected(ctx context.Context, name string, enabled bool) {
	h.eng.RebootAgentsAffectedByMcpChange(ctx, name, enabled)
}

func strOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}
