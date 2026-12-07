package service

import (
	"encoding/hex"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/web/runtime"
)

// NodeView is the browser/API read contract for nodes. Credentials are
// write-only: responses expose only whether a node has a token configured.
type NodeView struct {
	Id                  int      `json:"id" example:"1"`
	Name                string   `json:"name" example:"edge-1"`
	Remark              string   `json:"remark" example:"Primary edge"`
	Scheme              string   `json:"scheme" example:"https"`
	Address             string   `json:"address" example:"node.example.com"`
	Port                int      `json:"port" example:"2053"`
	BasePath            string   `json:"basePath" example:"/"`
	HasApiToken         bool     `json:"hasApiToken" example:"true"`
	Enable              bool     `json:"enable" example:"true"`
	AllowPrivateAddress bool     `json:"allowPrivateAddress" example:"false"`
	TlsVerifyMode       string   `json:"tlsVerifyMode" example:"verify"`
	PinnedCertSha256    string   `json:"pinnedCertSha256" example:""`
	InboundSyncMode     string   `json:"inboundSyncMode" example:"all"`
	InboundTags         []string `json:"inboundTags" example:"[\"in-443-tcp\"]"`
	OutboundTag         string   `json:"outboundTag" example:"direct"`
	Guid                string   `json:"guid" example:"node-guid"`
	Status              string   `json:"status" example:"online"`
	LastHeartbeat       int64    `json:"lastHeartbeat" example:"1700000000"`
	HeartbeatAgeMillis  *int64   `json:"heartbeatAgeMillis,omitempty" example:"1250"`
	LatencyMs           int      `json:"latencyMs" example:"42"`
	XrayVersion         string   `json:"xrayVersion" example:"25.10.31"`
	PanelVersion        string   `json:"panelVersion" example:"v3.x.x"`
	CpuPct              float64  `json:"cpuPct" example:"12.5"`
	MemPct              float64  `json:"memPct" example:"45.2"`
	MemUsed             uint64   `json:"memUsed" example:"536870912"`
	MemTotal            uint64   `json:"memTotal" example:"4294967296"`
	// Limited is the derived quota state: DataLimit > 0 and the charged
	// UsedTraffic has reached it. When a limited node is otherwise
	// online, Status is reported as "limited" (Rebecca's third state).
	Limited bool `json:"limited" example:"false"`
	UptimeSecs          uint64   `json:"uptimeSecs" example:"86400"`
	UnavailableMetrics  []string `json:"unavailableMetrics,omitempty"`
	NetUp               uint64   `json:"netUp" example:"2097152"`
	NetDown             uint64   `json:"netDown" example:"1048576"`
	LastError           string   `json:"lastError" example:""`
	XrayState           string   `json:"xrayState" example:"running"`
	XrayError           string   `json:"xrayError" example:""`
	ConfigDirty         bool     `json:"configDirty" example:"false"`
	ConfigDirtyAt       int64    `json:"configDirtyAt" example:"0"`
	InboundCount        int      `json:"inboundCount" example:"3"`
	ClientCount         int      `json:"clientCount" example:"25"`
	OnlineCount         int      `json:"onlineCount" example:"5"`
	OnlineTotalCount    int      `json:"onlineTotalCount" example:"9"`
	ActiveCount         int      `json:"activeCount" example:"20"`
	DisabledCount       int      `json:"disabledCount" example:"2"`
	DepletedCount       int      `json:"depletedCount" example:"1"`
	ParentGuid          string   `json:"parentGuid,omitempty" example:""`
	Transitive          bool     `json:"transitive,omitempty" example:"false"`
	CreatedAt           int64    `json:"createdAt" example:"1700000000"`
	UpdatedAt           int64    `json:"updatedAt" example:"1700003600"`

	// Agent flavour (§3): Kind is "panel" for a full remote panel or
	// "agent" for a pw-panel-node agent. The remaining fields are only
	// meaningful for agent nodes; HasAgentToken/HasProxyPass keep the
	// secrets write-only like HasApiToken.
	Kind            string `json:"kind" example:"panel"`
	Host            string `json:"host" example:"node.example.com"`
	AgentPort       int    `json:"agentPort" example:"23889"`
	HasAgentToken   bool   `json:"hasAgentToken" example:"false"`
	CertFingerprint string `json:"certFingerprint" example:""`
	Multiplier      int    `json:"multiplier" example:"1"`
	DataLimit       int64  `json:"dataLimit" example:"0"`
	UsedTraffic     int64  `json:"usedTraffic" example:"0"`
	UsedUp          int64  `json:"usedUp" example:"0"`
	UsedDown        int64  `json:"usedDown" example:"0"`
	// Note is kept for API compatibility only: it carries the same
	// merged value as Remark since the remark/note merge (wave-1).
	Note string `json:"note" example:""`
	Tags            string `json:"tags" example:""`
	ProxyEnabled    bool   `json:"proxyEnabled" example:"false"`
	ProxyType       string `json:"proxyType" example:"socks"`
	ProxyHost       string `json:"proxyHost" example:""`
	ProxyPort       int    `json:"proxyPort" example:"0"`
	ProxyUser       string `json:"proxyUser" example:""`
	HasProxyPass    bool   `json:"hasProxyPass" example:"false"`
	AgentVersion    string `json:"agentVersion" example:""`
	CoreUp          bool   `json:"coreUp" example:"false"`
	AgentEngines    string `json:"agentEngines" example:""`
	AgentConfigHash string `json:"agentConfigHash" example:""`
	AgentLastSeen   int64  `json:"agentLastSeen" example:"0"`
}

// mergeNodeRemark is the single surviving free-text value for a node:
// the universal remark with the legacy agent-only note folded in. A
// non-empty note is appended with "; " (or wins when remark is empty).
// The agent protocol (/node/v1/*) carries neither field — both are
// panel-side operator bookkeeping — so remark, the field every node
// kind has and the list displays, is the survivor.
func mergeNodeRemark(remark, note string) string {
	remark = strings.TrimSpace(remark)
	note = strings.TrimSpace(note)
	if note == "" {
		return remark
	}
	if remark == "" {
		return note
	}
	if remark == note {
		return remark
	}
	return remark + "; " + note
}

// nodeLimited reports the derived quota state: an agent node whose
// charged raw traffic has reached its DataLimit renders an empty
// config and serves nobody — Rebecca surfaces this as "limited".
func nodeLimited(n *model.Node) bool {
	return n != nil && n.DataLimit > 0 && n.UsedTraffic >= n.DataLimit
}

func toNodeView(n *model.Node) *NodeView {
	if n == nil {
		return nil
	}
	mergedRemark := mergeNodeRemark(n.Remark, n.Note)
	status := n.Status
	limited := nodeLimited(n)
	if limited && status == "online" {
		status = "limited"
	}
	return &NodeView{
		Id:                  n.Id,
		Name:                n.Name,
		Remark:              mergedRemark,
		Scheme:              n.Scheme,
		Address:             n.Address,
		Port:                n.Port,
		BasePath:            n.BasePath,
		HasApiToken:         n.ApiToken != "",
		Enable:              n.Enable,
		AllowPrivateAddress: n.AllowPrivateAddress,
		TlsVerifyMode:       n.TlsVerifyMode,
		PinnedCertSha256:    n.PinnedCertSha256,
		InboundSyncMode:     n.InboundSyncMode,
		InboundTags:         n.InboundTags,
		OutboundTag:         n.OutboundTag,
		Guid:                n.Guid,
		Status:              status,
		Limited:             limited,
		LastHeartbeat:       n.LastHeartbeat,
		LatencyMs:           n.LatencyMs,
		XrayVersion:         n.XrayVersion,
		PanelVersion:        n.PanelVersion,
		CpuPct:              n.CpuPct,
		MemPct:              n.MemPct,
		MemUsed:             n.MemUsed,
		MemTotal:            n.MemTotal,
		UptimeSecs:          n.UptimeSecs,
		UnavailableMetrics:  n.UnavailableMetrics,
		NetUp:               n.NetUp,
		NetDown:             n.NetDown,
		LastError:           n.LastError,
		XrayState:           n.XrayState,
		XrayError:           n.XrayError,
		ConfigDirty:         n.ConfigDirty,
		ConfigDirtyAt:       n.ConfigDirtyAt,
		InboundCount:        n.InboundCount,
		ClientCount:         n.ClientCount,
		OnlineCount:         n.OnlineCount,
		OnlineTotalCount:    n.OnlineTotalCount,
		ActiveCount:         n.ActiveCount,
		DisabledCount:       n.DisabledCount,
		DepletedCount:       n.DepletedCount,
		ParentGuid:          n.ParentGuid,
		Transitive:          n.Transitive,
		CreatedAt:           n.CreatedAt,
		UpdatedAt:           n.UpdatedAt,
		Kind:                n.Kind,
		Host:                n.Host,
		AgentPort:           n.AgentPort,
		HasAgentToken:       n.AgentToken != "",
		CertFingerprint:     n.CertFP,
		Multiplier:          n.Multiplier,
		DataLimit:           n.DataLimit,
		UsedTraffic:         n.UsedTraffic,
		UsedUp:              n.UsedUp,
		UsedDown:            n.UsedDown,
		Note:                mergedRemark,
		Tags:                n.Tags,
		ProxyEnabled:        n.ProxyEnabled,
		ProxyType:           n.ProxyType,
		ProxyHost:           n.ProxyHost,
		ProxyPort:           n.ProxyPort,
		ProxyUser:           n.ProxyUser,
		HasProxyPass:        n.ProxyPass != "",
		AgentVersion:        n.AgentVersion,
		CoreUp:              n.CoreUp,
		AgentEngines:        n.AgentEngines,
		AgentConfigHash:     n.AgentConfigHash,
		AgentLastSeen:       n.AgentLastSeen,
	}
}

func toNodeViews(nodes []*model.Node) []*NodeView {
	views := make([]*NodeView, 0, len(nodes))
	for _, node := range nodes {
		views = append(views, toNodeView(node))
	}
	return views
}

// NodeMutationRequest is the node write/probe contract. ApiToken is accepted
// only as input. On update, nil means keep the stored token; replacement and
// clearing are explicit and mutually exclusive.
type NodeMutationRequest struct {
	Id                  int      `json:"id" form:"id"`
	Name                string   `json:"name" form:"name" validate:"required"`
	Remark              string   `json:"remark" form:"remark"`
	Scheme              string   `json:"scheme" form:"scheme" validate:"omitempty,oneof=http https"`
	Address             string   `json:"address" form:"address" validate:"required"`
	Port                int      `json:"port" form:"port" validate:"gte=1,lte=65535"`
	BasePath            string   `json:"basePath" form:"basePath"`
	ApiToken            *string  `json:"apiToken,omitempty" form:"apiToken"`
	ClearApiToken       bool     `json:"clearApiToken,omitempty" form:"clearApiToken"`
	Enable              bool     `json:"enable" form:"enable"`
	AllowPrivateAddress bool     `json:"allowPrivateAddress" form:"allowPrivateAddress"`
	TlsVerifyMode       string   `json:"tlsVerifyMode" form:"tlsVerifyMode" validate:"omitempty,oneof=verify skip pin mtls"`
	PinnedCertSha256    string   `json:"pinnedCertSha256" form:"pinnedCertSha256"`
	InboundSyncMode     string   `json:"inboundSyncMode" form:"inboundSyncMode" validate:"omitempty,oneof=all selected"`
	InboundTags         []string `json:"inboundTags" form:"inboundTags"`
	OutboundTag         string   `json:"outboundTag" form:"outboundTag"`

	// Agent flavour (§3). Kind selects the flavour; for "agent" the
	// ApiToken field carries the agent bearer token, Address carries
	// the agent host, and CertFingerprint is the mandatory pinned
	// SHA-256 of the agent's certificate. ProxyPass is write-only
	// input like ApiToken; nil means keep the stored one on update.
	Kind            string  `json:"kind" form:"kind" validate:"omitempty,oneof=panel agent"`
	AgentPort       int     `json:"agentPort" form:"agentPort" validate:"omitempty,gte=1,lte=65535"`
	CertFingerprint string  `json:"certFingerprint" form:"certFingerprint"`
	Multiplier      int     `json:"multiplier" form:"multiplier" validate:"omitempty,gte=1,lte=100"`
	DataLimit       int64   `json:"dataLimit" form:"dataLimit" validate:"omitempty,gte=0"`
	Note            string  `json:"note" form:"note"`
	Tags            string  `json:"tags" form:"tags"`
	ProxyEnabled    bool    `json:"proxyEnabled" form:"proxyEnabled"`
	ProxyType       string  `json:"proxyType" form:"proxyType" validate:"omitempty,oneof=socks http"`
	ProxyHost       string  `json:"proxyHost" form:"proxyHost"`
	ProxyPort       int     `json:"proxyPort" form:"proxyPort" validate:"omitempty,gte=0,lte=65535"`
	ProxyUser       string  `json:"proxyUser" form:"proxyUser"`
	ProxyPass       *string `json:"proxyPass,omitempty" form:"proxyPass"`
}

func (r *NodeMutationRequest) validateCredentials(create bool) error {
	if r == nil {
		return common.NewError("node request is required")
	}
	if r.Kind == "agent" {
		// Agent flavour (§3): the apiToken field carries the agent
		// bearer token, and enrolment is impossible without the agent
		// port and the pinned certificate fingerprint.
		if create {
			if r.ApiToken == nil || strings.TrimSpace(*r.ApiToken) == "" {
				return common.NewError("agent token is required")
			}
			if r.AgentPort <= 0 {
				return common.NewError("agent port is required")
			}
			fp := runtime.NormalizeCertFP(r.CertFingerprint)
			if len(fp) != 64 {
				return common.NewError("agent certificate fingerprint must be a SHA-256 hex fingerprint")
			}
			if _, err := hex.DecodeString(fp); err != nil {
				return common.NewError("agent certificate fingerprint must be a SHA-256 hex fingerprint")
			}
		}
		if r.Multiplier < 0 || r.Multiplier > 100 {
			return common.NewError("multiplier must be between 1 and 100")
		}
		return nil
	}
	if r.ApiToken != nil && r.ClearApiToken {
		return common.NewError("apiToken and clearApiToken are mutually exclusive")
	}
	if r.ApiToken != nil {
		*r.ApiToken = strings.TrimSpace(*r.ApiToken)
		if *r.ApiToken == "" {
			if create {
				return common.NewError("apiToken is required unless mtls is enabled")
			}
			r.ApiToken = nil
		}
	}
	if create {
		if r.ClearApiToken {
			return common.NewError("credentials cannot be cleared while creating a node")
		}
		if r.ApiToken == nil && r.TlsVerifyMode != "mtls" {
			return common.NewError("apiToken is required unless mtls is enabled")
		}
	}
	if r.ClearApiToken && r.Enable && r.TlsVerifyMode != "mtls" {
		return common.NewError("disable the node or enable mtls before clearing its apiToken")
	}
	return nil
}

func (r *NodeMutationRequest) toNode() *model.Node {
	n := &model.Node{
		Id:   r.Id,
		Name: r.Name,
		// One free-text field: a note sent by an older client is folded
		// into remark here, and the note column is written empty.
		Remark:              mergeNodeRemark(r.Remark, r.Note),
		Scheme:              r.Scheme,
		Address:             r.Address,
		Port:                r.Port,
		BasePath:            r.BasePath,
		Enable:              r.Enable,
		AllowPrivateAddress: r.AllowPrivateAddress,
		TlsVerifyMode:       r.TlsVerifyMode,
		PinnedCertSha256:    r.PinnedCertSha256,
		InboundSyncMode:     r.InboundSyncMode,
		InboundTags:         r.InboundTags,
		OutboundTag:         r.OutboundTag,
	}
	if r.ApiToken != nil {
		n.ApiToken = *r.ApiToken
	}
	if r.Kind == "agent" {
		// Map the agent enrolment shape onto the node row: the panel
		// columns mirror host/port so generic node code sees a usable
		// address, and the agent token is carried in the ApiToken field
		// here — Create/Update move it into the agent token column
		// (encrypted) before persisting.
		n.Kind = "agent"
		n.Host = r.Address
		n.AgentPort = r.AgentPort
		if n.AgentPort <= 0 {
			n.AgentPort = r.Port
		}
		n.Port = n.AgentPort
		n.Scheme = "https"
		n.CertFP = runtime.NormalizeCertFP(r.CertFingerprint)
		n.TlsVerifyMode = "pin"
		n.PinnedCertSha256 = n.CertFP
		n.Multiplier = r.Multiplier
		if n.Multiplier <= 0 {
			n.Multiplier = 1
		}
		n.DataLimit = r.DataLimit
		n.Note = ""
		n.Tags = r.Tags
		n.ProxyEnabled = r.ProxyEnabled
		n.ProxyType = r.ProxyType
		n.ProxyHost = r.ProxyHost
		n.ProxyPort = r.ProxyPort
		n.ProxyUser = r.ProxyUser
		if r.ProxyPass != nil {
			n.ProxyPass = *r.ProxyPass
		}
	}
	return n
}
