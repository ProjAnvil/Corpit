package engine

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ZonePermission defines allowed operations within a trusted zone.
type ZonePermission uint8

const (
	ZoneRead    ZonePermission = 1 << iota // 1
	ZoneWrite                              // 2
	ZoneDelete                             // 4
	ZoneExecute                            // 8

	ZoneReadWrite = ZoneRead | ZoneWrite
	ZoneAll       = ZoneRead | ZoneWrite | ZoneDelete | ZoneExecute
)

// CommandRisk classifies the risk level of a shell command.
type CommandRisk int

const (
	RiskSafe      CommandRisk = iota // read-only, no side effects
	RiskModerate                     // write side effects, reversible
	RiskDangerous                    // irreversible or security-sensitive
	RiskUnknown                      // command not in classifier database
)

// SandboxDecision is the result of a sandbox evaluation.
type SandboxDecision int

const (
	SandboxAllow SandboxDecision = iota // auto-approve
	SandboxDeny                         // auto-reject
	SandboxAudit                        // allow but log a warning
)

// OperationType describes what kind of operation is being evaluated.
type OperationType string

const (
	OpFileRead   OperationType = "file_read"
	OpFileWrite  OperationType = "file_write"
	OpFileDelete OperationType = "file_delete"
	OpCommand    OperationType = "command"
	OpNetwork    OperationType = "network"
)

// SandboxRequest describes an operation to be evaluated by the sandbox.
type SandboxRequest struct {
	AgentID   string
	Operation OperationType
	Path      string // for file operations: target file/dir path
	Command   string // for command operations: the command to run
	Host      string // for network operations: target host
}

// SandboxResult is the outcome of a sandbox evaluation.
type SandboxResult struct {
	Decision SandboxDecision
	Reason   string
	Zone     string      // matched trusted zone path (if any)
	Risk     CommandRisk // for command operations
}

// cachedPolicy holds cached sandbox data for one agent.
type cachedPolicy struct {
	zones     []*repository.SandboxZone
	cmdPolicy *repository.CommandPolicy
}

// SandboxManager evaluates operations against agent sandbox policies.
type SandboxManager struct {
	repo     *repository.SandboxPolicyRepo
	eventBus *EventBus
	logger   *slog.Logger

	mu    sync.RWMutex
	cache map[string]*cachedPolicy // agentID → cached policy
}

// NewSandboxManager creates a SandboxManager.
func NewSandboxManager(repo *repository.SandboxPolicyRepo, eventBus *EventBus) *SandboxManager {
	return &SandboxManager{
		repo:     repo,
		eventBus: eventBus,
		logger:   slog.With("component", "sandbox_manager"),
		cache:    make(map[string]*cachedPolicy),
	}
}

// Descriptions InitAgentPolicy stamps on its auto-created zones.
// AlignSharedZone matches on these to replace only its own output —
// user-granted zones (DSN_26 ask-and-remember, UI) are never touched.
const (
	autoAgentZoneDesc = "agent workspace (auto)"
	autoCorpZoneDesc  = "corp workspace (auto)"
)

// InitAgentPolicy loads or creates the default sandbox policy for an agent.
// Call this during bootAgent to ensure every agent has a sandbox policy.
// sharedWorkspaceDir is the agent's working sandbox — the corp workspace, or
// a narrowed subpath of it when workspace_scope is configured.
func (sm *SandboxManager) InitAgentPolicy(ctx context.Context, agentID string, level agent.OrgLevel, workspaceDir, sharedWorkspaceDir string) error {
	// Check if zones already exist
	zones, err := sm.repo.ListZonesByAgentID(ctx, agentID)
	if err != nil {
		return err
	}

	if len(zones) == 0 {
		var defaultZones []*repository.SandboxZone

		// Agent's own directory (skills, memory, etc.)
		if workspaceDir != "" {
			absWS, _ := filepath.Abs(workspaceDir)
			defaultZones = append(defaultZones, &repository.SandboxZone{
				AgentID:     agentID,
				ZonePath:    absWS,
				Permissions: int(ZoneAll),
				Recursive:   true,
				Description: autoAgentZoneDesc,
			})
		}

		// Shared working sandbox (corp workspace or its narrowed scope)
		if sharedWorkspaceDir != "" {
			absCWS, _ := filepath.Abs(sharedWorkspaceDir)
			defaultZones = append(defaultZones, &repository.SandboxZone{
				AgentID:     agentID,
				ZonePath:    absCWS,
				Permissions: int(ZoneAll),
				Recursive:   true,
				Description: autoCorpZoneDesc,
			})
		}

		for _, z := range defaultZones {
			if err := sm.repo.CreateZone(ctx, z); err != nil {
				sm.logger.Warn("failed to create default zone", "agent", agentID, "path", z.ZonePath, "error", err)
			}
		}
	}

	// Check if command policy exists
	cmdPolicy, err := sm.repo.GetCommandPolicy(ctx, agentID)
	if err != nil {
		return err
	}
	if cmdPolicy == nil {
		cmdPolicy = defaultCommandPolicy(agentID, level)
		if err := sm.repo.UpsertCommandPolicy(ctx, cmdPolicy); err != nil {
			return err
		}
	}

	// Warm cache
	sm.loadCache(ctx, agentID)
	return nil
}

// AlignSharedZone reconciles an existing agent's auto-created corp-root zone
// with a narrowed workspace_scope: when the agent's working dir is a subpath
// of the corp workspace, the auto zone on the corp root is swapped for one on
// the narrowed dir. This matters for agents booted before workspace_scope
// existed (InitAgentPolicy only writes defaults when no zones exist — without
// this swap a stale corp-root ZoneAll would silently undo the narrowing).
// Only zones InitAgentPolicy itself created are replaced; zones the user
// granted via the DSN_26 ask-and-remember loop or the UI are left untouched.
// No-op when workingDir is the corp root (default scope).
func (sm *SandboxManager) AlignSharedZone(ctx context.Context, agentID, corpRoot, workingDir string) error {
	if workingDir == "" || corpRoot == "" {
		return nil
	}
	absRoot, _ := filepath.Abs(corpRoot)
	absWork, _ := filepath.Abs(workingDir)
	if absWork == absRoot {
		return nil
	}

	zones, err := sm.repo.ListZonesByAgentID(ctx, agentID)
	if err != nil {
		return err
	}
	hasWorkZone := false
	for _, z := range zones {
		if z.ZonePath == absWork {
			hasWorkZone = true
			continue
		}
		if z.ZonePath == absRoot && z.Description == autoCorpZoneDesc {
			if err := sm.repo.DeleteZone(ctx, z.ID); err != nil {
				return fmt.Errorf("remove stale corp-root zone: %w", err)
			}
		}
	}
	if !hasWorkZone {
		if err := sm.repo.CreateZone(ctx, &repository.SandboxZone{
			AgentID:     agentID,
			ZonePath:    absWork,
			Permissions: int(ZoneAll),
			Recursive:   true,
			Description: autoCorpZoneDesc,
		}); err != nil {
			return fmt.Errorf("create scoped corp zone: %w", err)
		}
	}
	sm.loadCache(ctx, agentID)
	return nil
}

// Evaluate checks whether an operation is permitted by the agent's sandbox policy.
func (sm *SandboxManager) Evaluate(ctx context.Context, req SandboxRequest) SandboxResult {
	cp := sm.getCached(ctx, req.AgentID)
	if cp == nil {
		return SandboxResult{Decision: SandboxDeny, Reason: "no sandbox policy found"}
	}

	switch req.Operation {
	case OpFileRead:
		return sm.evaluateFilePath(cp, req.Path, ZoneRead)
	case OpFileWrite:
		return sm.evaluateFilePath(cp, req.Path, ZoneWrite)
	case OpFileDelete:
		return sm.evaluateFilePath(cp, req.Path, ZoneDelete)
	case OpCommand:
		return sm.evaluateCommand(cp, req.Command, req.Path)
	case OpNetwork:
		return sm.evaluateNetwork(cp, req.Host)
	default:
		return SandboxResult{Decision: SandboxDeny, Reason: "unknown operation type"}
	}
}

// AddTrustedZone adds a trusted zone for an agent and invalidates cache.
func (sm *SandboxManager) AddTrustedZone(ctx context.Context, agentID, zonePath string, perms ZonePermission, recursive bool, desc string) error {
	absPath, _ := filepath.Abs(zonePath)
	z := &repository.SandboxZone{
		AgentID:     agentID,
		ZonePath:    absPath,
		Permissions: int(perms),
		Recursive:   recursive,
		Description: desc,
	}
	if err := sm.repo.CreateZone(ctx, z); err != nil {
		return err
	}
	sm.invalidateCache(agentID)
	return nil
}

// RemoveTrustedZone removes a trusted zone by ID and invalidates cache.
func (sm *SandboxManager) RemoveTrustedZone(ctx context.Context, agentID, zoneID string) error {
	if err := sm.repo.DeleteZone(ctx, zoneID); err != nil {
		return err
	}
	sm.invalidateCache(agentID)
	return nil
}

// ListTrustedZones returns all zones for an agent.
func (sm *SandboxManager) ListTrustedZones(ctx context.Context, agentID string) ([]*repository.SandboxZone, error) {
	return sm.repo.ListZonesByAgentID(ctx, agentID)
}

// GetCommandPolicy returns the command policy for an agent.
func (sm *SandboxManager) GetCommandPolicy(ctx context.Context, agentID string) (*repository.CommandPolicy, error) {
	return sm.repo.GetCommandPolicy(ctx, agentID)
}

// UpdateCommandPolicy replaces the command policy for an agent.
func (sm *SandboxManager) UpdateCommandPolicy(ctx context.Context, p *repository.CommandPolicy) error {
	if err := sm.repo.UpsertCommandPolicy(ctx, p); err != nil {
		return err
	}
	sm.invalidateCache(p.AgentID)
	return nil
}

// --- internal evaluation methods ---

func (sm *SandboxManager) evaluateFilePath(cp *cachedPolicy, targetPath string, required ZonePermission) SandboxResult {
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return SandboxResult{Decision: SandboxDeny, Reason: "invalid path"}
	}
	absTarget = filepath.Clean(absTarget)

	for _, z := range cp.zones {
		zonePath := filepath.Clean(z.ZonePath)
		perm := ZonePermission(z.Permissions)

		if perm&required == 0 {
			continue // zone doesn't grant the needed permission
		}

		if z.Recursive {
			// Check if target is under the zone path (or is the zone path itself)
			if absTarget == zonePath || strings.HasPrefix(absTarget, zonePath+string(filepath.Separator)) {
				return SandboxResult{
					Decision: SandboxAllow,
					Reason:   "within trusted zone",
					Zone:     zonePath,
				}
			}
		} else {
			// Non-recursive: target must be a direct child of zone path
			parent := filepath.Dir(absTarget)
			if parent == zonePath {
				return SandboxResult{
					Decision: SandboxAllow,
					Reason:   "direct child of trusted zone",
					Zone:     zonePath,
				}
			}
		}
	}

	return SandboxResult{
		Decision: SandboxDeny,
		Reason:   "path not in any trusted zone",
	}
}

func (sm *SandboxManager) evaluateCommand(cp *cachedPolicy, command, workDir string) SandboxResult {
	cmdPolicy := cp.cmdPolicy
	if cmdPolicy == nil {
		return SandboxResult{Decision: SandboxDeny, Reason: "no command policy"}
	}

	cmdBase := extractCommandBase(command)

	// Check explicit deny list first
	denied := repository.SplitCSV(cmdPolicy.DeniedCommands)
	for _, d := range denied {
		if matchCommand(cmdBase, d) {
			return SandboxResult{
				Decision: SandboxDeny,
				Reason:   "command in deny list: " + d,
				Risk:     RiskDangerous,
			}
		}
	}

	// Check explicit allow list (overrides risk classification)
	allowed := repository.SplitCSV(cmdPolicy.AllowedCommands)
	for _, a := range allowed {
		if matchCommand(cmdBase, a) {
			return SandboxResult{
				Decision: SandboxAllow,
				Reason:   "command in allow list: " + a,
				Risk:     ClassifyCommand(command),
			}
		}
	}

	// Classify by risk level
	risk := ClassifyCommand(command)
	switch risk {
	case RiskSafe:
		if cmdPolicy.AllowSafe {
			return SandboxResult{Decision: SandboxAllow, Reason: "safe command allowed", Risk: risk}
		}
		return SandboxResult{Decision: SandboxDeny, Reason: "safe commands disabled", Risk: risk}
	case RiskModerate:
		if cmdPolicy.AllowModerate {
			// If a working dir is provided, check it's in a trusted zone
			if workDir != "" {
				fileResult := sm.evaluateFilePath(cp, workDir, ZoneExecute)
				if fileResult.Decision == SandboxAllow {
					return SandboxResult{Decision: SandboxAllow, Reason: "moderate command in trusted zone", Risk: risk, Zone: fileResult.Zone}
				}
				return SandboxResult{Decision: SandboxDeny, Reason: "moderate command outside trusted zone", Risk: risk}
			}
			return SandboxResult{Decision: SandboxAllow, Reason: "moderate command allowed", Risk: risk}
		}
		return SandboxResult{Decision: SandboxDeny, Reason: "moderate commands disabled", Risk: risk}
	case RiskDangerous:
		if cmdPolicy.AllowDangerous {
			return SandboxResult{Decision: SandboxAudit, Reason: "dangerous command allowed (audit)", Risk: risk}
		}
		// DSN_26: populate Zone so the enforcer can classify this as a
		// "work-product-dangerous" denial (in-zone) vs an out-of-zone command.
		// We check whether the command's working directory is inside a trusted
		// zone without changing the deny decision.
		zone := ""
		if workDir != "" {
			if fr := sm.evaluateFilePath(cp, workDir, ZoneExecute); fr.Decision == SandboxAllow {
				zone = fr.Zone
			}
		}
		return SandboxResult{Decision: SandboxDeny, Reason: "dangerous command blocked", Risk: risk, Zone: zone}
	default:
		// Unknown commands: treat as moderate
		if cmdPolicy.AllowModerate {
			return SandboxResult{Decision: SandboxAudit, Reason: "unknown command risk, treating as moderate (audit)", Risk: RiskUnknown}
		}
		return SandboxResult{Decision: SandboxDeny, Reason: "unknown command blocked", Risk: RiskUnknown}
	}
}

func (sm *SandboxManager) evaluateNetwork(cp *cachedPolicy, host string) SandboxResult {
	cmdPolicy := cp.cmdPolicy
	if cmdPolicy == nil {
		return SandboxResult{Decision: SandboxDeny, Reason: "no command policy"}
	}

	if !cmdPolicy.AllowOutbound {
		return SandboxResult{Decision: SandboxDeny, Reason: "outbound network disabled"}
	}

	// Check denied hosts
	deniedHosts := repository.SplitCSV(cmdPolicy.DeniedHosts)
	for _, dh := range deniedHosts {
		if matchHost(host, dh) {
			return SandboxResult{Decision: SandboxDeny, Reason: "host denied: " + dh}
		}
	}

	// Check allowed hosts (if non-empty, only these are permitted)
	allowedHosts := repository.SplitCSV(cmdPolicy.AllowedHosts)
	if len(allowedHosts) > 0 {
		for _, ah := range allowedHosts {
			if matchHost(host, ah) {
				return SandboxResult{Decision: SandboxAllow, Reason: "host allowed: " + ah}
			}
		}
		return SandboxResult{Decision: SandboxDeny, Reason: "host not in allowed list"}
	}

	return SandboxResult{Decision: SandboxAllow, Reason: "outbound allowed, no host restrictions"}
}

// --- cache management ---

func (sm *SandboxManager) getCached(ctx context.Context, agentID string) *cachedPolicy {
	sm.mu.RLock()
	cp, ok := sm.cache[agentID]
	sm.mu.RUnlock()
	if ok {
		return cp
	}
	return sm.loadCache(ctx, agentID)
}

func (sm *SandboxManager) loadCache(ctx context.Context, agentID string) *cachedPolicy {
	zones, err := sm.repo.ListZonesByAgentID(ctx, agentID)
	if err != nil {
		sm.logger.Error("failed to load sandbox zones", "agent", agentID, "error", err)
		return nil
	}
	cmdPolicy, err := sm.repo.GetCommandPolicy(ctx, agentID)
	if err != nil {
		sm.logger.Error("failed to load command policy", "agent", agentID, "error", err)
		return nil
	}
	cp := &cachedPolicy{zones: zones, cmdPolicy: cmdPolicy}

	sm.mu.Lock()
	sm.cache[agentID] = cp
	sm.mu.Unlock()
	return cp
}

func (sm *SandboxManager) invalidateCache(agentID string) {
	sm.mu.Lock()
	delete(sm.cache, agentID)
	sm.mu.Unlock()
}

// --- command classification ---

// builtinRiskMap maps command base names or patterns to risk levels.
var builtinRiskMap = map[string]CommandRisk{
	// Safe: read-only / no side effects
	"ls": RiskSafe, "cat": RiskSafe, "grep": RiskSafe, "rg": RiskSafe,
	"find": RiskSafe, "head": RiskSafe, "tail": RiskSafe, "wc": RiskSafe,
	"echo": RiskSafe, "pwd": RiskSafe, "which": RiskSafe, "env": RiskSafe,
	"date": RiskSafe, "whoami": RiskSafe, "uname": RiskSafe,
	"diff": RiskSafe, "file": RiskSafe, "stat": RiskSafe,
	"sort": RiskSafe, "uniq": RiskSafe, "awk": RiskSafe, "sed": RiskSafe,
	"go build": RiskSafe, "go test": RiskSafe, "go vet": RiskSafe, "go fmt": RiskSafe,
	"go version": RiskSafe,
	"npm test":   RiskSafe, "npm run lint": RiskSafe, "npm run build": RiskSafe,
	"npx tsc": RiskSafe, "npx vue-tsc": RiskSafe,
	"python -m pytest": RiskSafe, "cargo test": RiskSafe, "cargo build": RiskSafe,
	"make": RiskSafe,

	// Moderate: write side effects, usually reversible
	"mkdir": RiskModerate, "cp": RiskModerate, "mv": RiskModerate, "touch": RiskModerate,
	"tee": RiskModerate, "patch": RiskModerate,
	"git add": RiskModerate, "git commit": RiskModerate, "git checkout": RiskModerate,
	"git branch": RiskModerate, "git stash": RiskModerate, "git merge": RiskModerate,
	"git diff": RiskSafe, "git status": RiskSafe, "git log": RiskSafe,
	"npm install": RiskModerate, "go mod tidy": RiskModerate,
	"pip install": RiskModerate, "cargo add": RiskModerate,

	// Dangerous: irreversible or security sensitive
	"rm":               RiskDangerous,
	"rmdir":            RiskDangerous,
	"chmod":            RiskDangerous,
	"chown":            RiskDangerous,
	"sudo":             RiskDangerous,
	"su":               RiskDangerous,
	"git push":         RiskDangerous,
	"git push --force": RiskDangerous,
	"git reset --hard": RiskDangerous,
	"git rebase":       RiskDangerous,
	"docker":           RiskDangerous,
	"kill":             RiskDangerous,
	"pkill":            RiskDangerous,
	"dd":               RiskDangerous,
	"mkfs":             RiskDangerous,
	"curl":             RiskDangerous,
	"wget":             RiskDangerous,
	"ssh":              RiskDangerous,
	"scp":              RiskDangerous,
	"nc":               RiskDangerous,
	"nmap":             RiskDangerous,
	"python -c":        RiskDangerous,
	"node -e":          RiskDangerous,
	"eval":             RiskDangerous,
	"exec":             RiskDangerous,
	"source":           RiskDangerous,

	// Shell interpreters (DSN_23 §18.2-A): invoking any shell directly can
	// execute arbitrary input, so they are classified Dangerous. Covers both
	// bare invocation (`sh script.sh`) and explicit -c (`bash -c '...'`),
	// which the prefix matcher (:502-518) resolves via the two/three-word
	// lookups below.
	"sh":      RiskDangerous,
	"bash":    RiskDangerous,
	"zsh":     RiskDangerous,
	"dash":    RiskDangerous,
	"fish":    RiskDangerous,
	"ksh":     RiskDangerous,
	"ash":     RiskDangerous,
	"csh":     RiskDangerous,
	"tcsh":    RiskDangerous,
	"sh -c":   RiskDangerous,
	"bash -c": RiskDangerous,

	// Other interpreters capable of running arbitrary code.
	"perl":    RiskDangerous,
	"perl -e": RiskDangerous,
	"ruby":    RiskDangerous,
	"ruby -e": RiskDangerous,
	"node":    RiskDangerous,
	"python":  RiskDangerous,
}

// aggregateRisk combines the per-segment risks of a command chain (split on
// `|`, `&&`, or `;`) into a single risk level.
//
// Semantics (DSN_23 §18.2-C): among segments with a KNOWN risk (Safe /
// Moderate / Dangerous) the maximum wins; an unknown segment is ignored
// unless EVERY segment is unknown, in which case the result is RiskUnknown.
// This prevents a single unrecognized command (e.g. `sh` before it was
// registered, or some custom interpreter) from drowning out a known-dangerous
// segment like `curl` in `echo foo | curl ... | sh`.
//
// Edge cases:
//   - empty input → RiskSafe
//   - single segment → that segment's risk (unchanged from prior behavior)
//   - all unknown → RiskUnknown
//   - mixed known/unknown → max of the known risks
func aggregateRisk(risks []CommandRisk) CommandRisk {
	if len(risks) == 0 {
		return RiskSafe
	}
	maxKnown := RiskSafe
	hasKnown := false
	hasUnknown := false
	for _, r := range risks {
		if r == RiskUnknown {
			hasUnknown = true
			continue
		}
		hasKnown = true
		if r > maxKnown {
			maxKnown = r
		}
	}
	switch {
	case hasKnown:
		return maxKnown
	case hasUnknown:
		return RiskUnknown
	default:
		return RiskSafe
	}
}

// ClassifyCommand returns the risk level of a shell command.
func ClassifyCommand(command string) CommandRisk {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return RiskSafe
	}

	// Classify the riskiest segment across pipe / && / ; chains. All three
	// separators use the same aggregation rule (aggregateRisk), which ensures
	// an unknown segment never overrides a known-dangerous one (DSN_23 §18.2-C).
	if strings.Contains(cmd, "|") {
		risks := make([]CommandRisk, 0, strings.Count(cmd, "|")+1)
		for _, segment := range strings.Split(cmd, "|") {
			risks = append(risks, ClassifyCommand(strings.TrimSpace(segment)))
		}
		return aggregateRisk(risks)
	}

	for _, sep := range []string{"&&", ";"} {
		if strings.Contains(cmd, sep) {
			risks := make([]CommandRisk, 0, strings.Count(cmd, sep)+1)
			for _, segment := range strings.Split(cmd, sep) {
				risks = append(risks, ClassifyCommand(strings.TrimSpace(segment)))
			}
			return aggregateRisk(risks)
		}
	}

	// Check full command first, then first three words, first two words, then first word
	words := strings.Fields(cmd)
	if len(words) >= 3 {
		threeWord := words[0] + " " + words[1] + " " + words[2]
		if risk, ok := builtinRiskMap[threeWord]; ok {
			return risk
		}
	}
	if len(words) >= 2 {
		twoWord := words[0] + " " + words[1]
		if risk, ok := builtinRiskMap[twoWord]; ok {
			return risk
		}
	}
	if risk, ok := builtinRiskMap[words[0]]; ok {
		return risk
	}

	return RiskUnknown
}

// extractCommandBase returns the first word (executable name) of a command.
func extractCommandBase(command string) string {
	cmd := strings.TrimSpace(command)
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// matchCommand checks if a command base matches a pattern.
// Supports exact match and prefix match (e.g., "rm" matches "rm -rf /").
func matchCommand(cmdBase, pattern string) bool {
	return strings.EqualFold(cmdBase, pattern) || strings.EqualFold(cmdBase, strings.Fields(pattern)[0])
}

// matchHost checks if a host matches a pattern.
// Supports exact match and suffix match (e.g., "api.example.com" matches "*.example.com").
func matchHost(host, pattern string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	if host == pattern {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:] // ".example.com"
		return strings.HasSuffix(host, suffix)
	}
	return false
}

// defaultCommandPolicy returns a default command policy based on org level.
func defaultCommandPolicy(agentID string, level agent.OrgLevel) *repository.CommandPolicy {
	p := &repository.CommandPolicy{
		AgentID:       agentID,
		AllowSafe:     true,
		AllowModerate: true,
		AllowOutbound: false,
	}

	switch level {
	case agent.LevelCEO:
		p.AllowDangerous = false // Even CEO gets audited for dangerous; can override
		p.AllowOutbound = true
	case agent.LevelVP:
		p.AllowOutbound = true
	case agent.LevelManager:
		// defaults are fine
	case agent.LevelIC:
		// defaults are fine
	}

	return p
}
