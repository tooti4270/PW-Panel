package model

// §8 black-box groups (PasarGuard model), ported from the fork
// (vpn-ui-coresettings/database/model/group.go, spec docs/groups.md).
//
// A Group is a named bundle of inbounds handed to an admin or reseller as a
// unit. The assignee may create clients on the group's inbounds, but the
// inbounds themselves stay a BLACK BOX: they see a display alias, never the
// real remark, protocol, port, address or settings (see
// internal/web/service/group.go).
//
// The group also carries a shared POOL: a cap on the total usage bytes and
// on the number of live clients created under it. The pool is a CAP, not a
// second wallet — a group client's bytes are still charged exactly once, to
// its creator's own ledger (ResellerClient for a reseller); the pool only
// refuses creations that would push the group's aggregate past its caps.
//
// NOTE: this is a DIFFERENT feature from ClientGroup (client_groups), v3's
// client label at /panel/api/clients/groups. The two coexist untouched.

// Group is one bundle. Created and mutated by super admins only.
type Group struct {
	Id   int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name string `json:"name" gorm:"uniqueIndex"`
	Note string `json:"note"`

	// VolumeCapBytes caps the SUM of the usage bytes of the group's live
	// clients (the same per-client usage figures the reseller accounting
	// attributes to each client's owner). 0 = unlimited.
	VolumeCapBytes int64 `json:"volumeCapBytes" gorm:"default:0"`
	// MaxClients caps the number of live GroupClient rows. 0 = unlimited.
	MaxClients int `json:"maxClients" gorm:"default:0"`
	// Frozen blocks new creations under the group; Freeze/Unfreeze also
	// disable/restore the group's existing clients (see GroupFreezeState).
	Frozen bool `json:"frozen" gorm:"default:0"`

	// Pool-cutoff worker state, mirroring ResellerProfile's cutoff fields:
	// set when the pool worker disabled this group's live clients because
	// the pool hit VolumeCapBytes, so the restore knows exactly which
	// emails it switched off. Internal bookkeeping: never serialized.
	CutoffActive  bool   `json:"-" gorm:"default:0"`
	CutoffClients string `json:"-" gorm:"default:''"`

	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime"`
}

func (Group) TableName() string { return "groups" }

// GroupInbound is one inbound's membership in one group, with the display
// alias assignees see instead of the real remark. Alias may be empty; reads
// then fall back to a neutral "Inbound #<id>" (GroupService.DisplayAlias) —
// never to Inbound.Remark for a non-super caller.
type GroupInbound struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	GroupId   int    `json:"groupId" gorm:"uniqueIndex:idx_group_inbound,priority:1;index"`
	InboundId int    `json:"inboundId" gorm:"uniqueIndex:idx_group_inbound,priority:2;index"`
	Alias     string `json:"alias"`
}

func (GroupInbound) TableName() string { return "group_inbounds" }

// GroupAssignment hands one group to one user (an admin or a reseller).
// Unique per (group, user): re-assigning is a no-op, transferring replaces
// the source row's user atomically (see GroupService.Transfer).
type GroupAssignment struct {
	Id      int `json:"id" gorm:"primaryKey;autoIncrement"`
	GroupId int `json:"groupId" gorm:"uniqueIndex:idx_group_assignment,priority:1;index"`
	UserId  int `json:"userId" gorm:"uniqueIndex:idx_group_assignment,priority:2;index"`
}

func (GroupAssignment) TableName() string { return "group_assignments" }

// GroupClient records that a client was created UNDER a group: the creation
// drew on the group's pool, so the client counts against the group's caps
// for as long as this row lives. Email is the panel-wide account identity,
// exactly as ResellerClient keys clients.
//
// UserId is the creator (the assignee who created the client). It scopes the
// black-box list payload (an assignee sees only their own clients on a
// group-only inbound) and survives a transfer untouched: transferring a
// group moves future creation rights, not existing clients.
type GroupClient struct {
	Id      int    `json:"id" gorm:"primaryKey;autoIncrement"`
	GroupId int    `json:"groupId" gorm:"index"`
	Email   string `json:"email" gorm:"uniqueIndex"`
	UserId  int    `json:"userId" gorm:"index"`
}

func (GroupClient) TableName() string { return "group_clients" }

// GroupFreezeState is one client's snapshotted enable flag on one inbound,
// taken by Freeze so Unfreeze can restore EXACTLY it (a client that was
// already disabled stays disabled). One row per (group, email, inbound):
// a client lives on N inbounds and the membership switch is per inbound,
// so the snapshot is too. Rows exist only while the group is frozen;
// Unfreeze consumes and deletes them.
type GroupFreezeState struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	GroupId    int    `json:"groupId" gorm:"uniqueIndex:idx_group_freeze,priority:1;index"`
	Email      string `json:"email" gorm:"uniqueIndex:idx_group_freeze,priority:2"`
	InboundId  int    `json:"inboundId" gorm:"uniqueIndex:idx_group_freeze,priority:3"`
	PrevEnable bool   `json:"prevEnable" gorm:"default:0"`
}

func (GroupFreezeState) TableName() string { return "group_freeze_states" }

// ClientGroupMembership assigns one client to one inbound Group: the
// client's effective inbound set is the UNION of its groups' inbounds.
// This is the ONLY client→inbound assignment the panel UI writes — the
// client form picks groups, never inbounds — and client_inbounds is the
// materialized expansion of these rows, reconciled by the service layer
// (ClientService.SetClientGroups) whenever memberships or a group's
// contents change. It is distinct from GroupClient above: that row is §8
// pool provenance (who created the client under which group), this row is
// the client's live group assignment.
type ClientGroupMembership struct {
	ClientId  int   `json:"clientId" gorm:"primaryKey;column:client_id;index"`
	GroupId   int   `json:"groupId" gorm:"primaryKey;column:group_id;index"`
	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (ClientGroupMembership) TableName() string { return "client_group_memberships" }
