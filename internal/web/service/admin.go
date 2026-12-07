package service

// §7a multi-admin + permission-profile management (fork web/service/admin.go
// + admin_profile.go, adapted). Rules:
//   - only the super admin manages admins;
//   - a non-super admin (even with a hypothetical grant) cannot edit the
//     super admin, and nobody can grant permissions they do not hold;
//   - a disabled admin cannot log in (enforced in CheckUser/session);
//   - the super admin cannot be disabled, demoted or deleted.

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/crypto"
)

type AdminService struct{}

var (
	ErrOnlySuperAdmin     = errors.New("only the super admin manages admins")
	ErrCannotEditSuper    = errors.New("the super admin cannot be edited here")
	ErrGrantBeyondOwn     = errors.New("you cannot grant permissions you do not hold")
	ErrUsernameTaken      = errors.New("that username is already taken")
	ErrAdminNotFound      = errors.New("admin not found")
	ErrProfileNotFound    = errors.New("profile not found")
	ErrProfileNameTaken   = errors.New("that profile name is already taken")
	ErrSuperAdminImmutable = errors.New("the super admin cannot be disabled or deleted")
)

// ResolveProfile loads the user's PermissionProfile into ResolvedProfile
// (the session calls this on every request — fork's ResolvedProfile pattern).
func ResolveProfile(u *model.User) {
	if u == nil || u.ProfileId <= 0 {
		return
	}
	p := &model.PermissionProfile{}
	if err := database.GetDB().Where("id = ?", u.ProfileId).First(p).Error; err == nil {
		u.ResolvedProfile = p
	}
}

func (s *AdminService) ListAdmins(actor *model.User) ([]model.User, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return nil, ErrOnlySuperAdmin
	}
	var users []model.User
	err := database.GetDB().Where("deleted = ?", false).Order("id ASC").Find(&users).Error
	if err != nil {
		return nil, err
	}
	for i := range users {
		users[i].Password = ""
		users[i].TwoFactorToken = ""
		ResolveProfile(&users[i])
	}
	return users, nil
}

type AdminInput struct {
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	Nickname    string   `json:"nickname"`
	Permissions []string `json:"permissions"`
	ProfileId   int      `json:"profileId"`
	IsReseller  bool     `json:"isReseller"`
	Enable      *bool    `json:"enable"`
	// Wave-1 lifecycle levers (plain admins; ignored for the super admin).
	ExpireAt         int64  `json:"expireAt"` // unix seconds; 0 = never
	UsersLimit       int    `json:"usersLimit"`
	DataLimitBytes   int64  `json:"dataLimitBytes"`
	TrafficLimitMode string `json:"trafficLimitMode"` // used | created
}

func (s *AdminService) checkGrant(actor *model.User, mask model.Permission, profileId int) error {
	if actor.IsSuperAdmin {
		return nil
	}
	// Non-super actors may only be here via a future delegation; enforce the
	// fork rule anyway: never grant what you do not hold.
	if !actor.EffectivePermissions().Has(mask) {
		return ErrGrantBeyondOwn
	}
	if profileId > 0 {
		p := &model.PermissionProfile{}
		if err := database.GetDB().Where("id = ?", profileId).First(p).Error; err != nil {
			return ErrProfileNotFound
		}
		if !actor.EffectivePermissions().Has(p.Permissions) {
			return ErrGrantBeyondOwn
		}
	}
	return nil
}

func (s *AdminService) CreateAdmin(actor *model.User, in AdminInput) (*model.User, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return nil, ErrOnlySuperAdmin
	}
	if strings.TrimSpace(in.Username) == "" || in.Password == "" {
		return nil, errors.New("username and password are required")
	}
	mask := model.PermissionsFromSlugs(in.Permissions)
	if err := s.checkGrant(actor, mask, in.ProfileId); err != nil {
		return nil, err
	}
	var n int64
	if err := database.GetDB().Model(&model.User{}).Where("username = ?", in.Username).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrUsernameTaken
	}
	hash, err := crypto.HashPasswordAsBcrypt(in.Password)
	if err != nil {
		return nil, err
	}
	enable := true
	if in.Enable != nil {
		enable = *in.Enable
	}
	u := &model.User{
		Username: in.Username, Password: hash, Nickname: in.Nickname,
		Permissions: mask, ProfileId: in.ProfileId, IsReseller: in.IsReseller,
		Enable: enable, CreatedBy: actor.Id,
		ExpireAt: in.ExpireAt, UsersLimit: in.UsersLimit,
		DataLimitBytes: in.DataLimitBytes,
		TrafficLimitMode: model.NormalizeTrafficLimitMode(in.TrafficLimitMode),
	}
	if err := database.GetDB().Create(u).Error; err != nil {
		return nil, err
	}
	if u.IsReseller {
		if err := database.GetDB().Create(&model.ResellerProfile{UserId: u.Id, CreatedBy: actor.Id, LowBalancePercent: 10}).Error; err != nil {
			_ = database.GetDB().Delete(u).Error
			return nil, err
		}
	}
	u.Password = ""
	return u, nil
}

func (s *AdminService) UpdateAdmin(actor *model.User, id int, in AdminInput) error {
	if actor == nil || !actor.IsSuperAdmin {
		return ErrOnlySuperAdmin
	}
	target := &model.User{}
	if err := database.GetDB().Where("id = ?", id).First(target).Error; err != nil {
		return ErrAdminNotFound
	}
	if target.Deleted {
		return ErrAdminNotFound
	}
	if target.IsSuperAdmin && actor.Id != target.Id {
		return ErrCannotEditSuper
	}
	if target.IsSuperAdmin && in.Enable != nil && !*in.Enable {
		return ErrSuperAdminImmutable
	}
	mask := model.PermissionsFromSlugs(in.Permissions)
	if err := s.checkGrant(actor, mask, in.ProfileId); err != nil {
		return err
	}
	updates := map[string]any{
		"nickname": in.Nickname, "permissions": int64(mask), "profile_id": in.ProfileId,
		"login_epoch": gorm.Expr("login_epoch + 1"),
	}
	if !target.IsSuperAdmin {
		// Lifecycle levers never apply to the super admin's own record.
		updates["expire_at"] = in.ExpireAt
		updates["users_limit"] = in.UsersLimit
		updates["data_limit_bytes"] = in.DataLimitBytes
		updates["traffic_limit_mode"] = model.NormalizeTrafficLimitMode(in.TrafficLimitMode)
	}
	if in.Enable != nil {
		updates["enable"] = *in.Enable
	}
	if in.Username != "" && in.Username != target.Username {
		var n int64
		if err := database.GetDB().Model(&model.User{}).Where("username = ? AND id <> ?", in.Username, id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrUsernameTaken
		}
		updates["username"] = in.Username
	}
	if in.Password != "" {
		hash, err := crypto.HashPasswordAsBcrypt(in.Password)
		if err != nil {
			return err
		}
		updates["password"] = hash
	}
	// Role flips create/remove the wallet row in the same breath.
	if in.IsReseller != target.IsReseller {
		updates["is_reseller"] = in.IsReseller
		if in.IsReseller {
			_ = database.GetDB().Where("user_id = ?", id).FirstOrCreate(&model.ResellerProfile{UserId: id, CreatedBy: actor.Id, LowBalancePercent: 10}).Error
		}
	}
	return database.GetDB().Model(&model.User{}).Where("id = ?", id).Updates(updates).Error
}

func (s *AdminService) DeleteAdmin(actor *model.User, id int) error {
	if actor == nil || !actor.IsSuperAdmin {
		return ErrOnlySuperAdmin
	}
	target := &model.User{}
	if err := database.GetDB().Where("id = ?", id).First(target).Error; err != nil {
		return ErrAdminNotFound
	}
	if target.Deleted {
		return ErrAdminNotFound
	}
	if target.IsSuperAdmin {
		return ErrSuperAdminImmutable
	}
	if target.IsReseller {
		rs := &ResellerService{}
		if n, err := rs.ActiveClientCount(id); err != nil {
			return err
		} else if n > 0 {
			return ErrResellerHasClients
		}
	}
	// Soft delete (wave-1): the row, wallet profile, grants and the whole
	// ledger history stay — only login dies and the lists stop showing it.
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		return softDeleteUserTx(tx, id)
	})
}

// softDeleteUserTx marks a user deleted: login refused (enable=false is
// what CheckUser and the session loader enforce), sessions revoked via
// the login-epoch bump, record + wallet + ledger preserved for audit.
func softDeleteUserTx(tx *gorm.DB, id int) error {
	return tx.Model(&model.User{}).Where("id = ?", id).Updates(map[string]any{
		"deleted": true, "enable": false,
		"login_epoch": gorm.Expr("login_epoch + 1"),
	}).Error
}

// BulkSetAdminEnable flips enable for many admins at once (admins-table
// bulk bar). The super admin and the actor's own row are always skipped;
// deleted rows are skipped. Returns how many rows actually changed.
func (s *AdminService) BulkSetAdminEnable(actor *model.User, ids []int, enable bool) (int, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return 0, ErrOnlySuperAdmin
	}
	changed := 0
	for _, id := range ids {
		if id == actor.Id {
			continue
		}
		target := &model.User{}
		if err := database.GetDB().Where("id = ?", id).First(target).Error; err != nil {
			continue
		}
		if target.IsSuperAdmin || target.Deleted || target.Enable == enable {
			continue
		}
		updates := map[string]any{"enable": enable}
		if !enable {
			updates["login_epoch"] = gorm.Expr("login_epoch + 1")
		}
		if err := database.GetDB().Model(&model.User{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// BulkDeleteAdmins soft-deletes many admins at once, skipping the super
// admin and the actor. A reseller with live clients blocks only its own
// row; the first such error is reported after the rest are processed.
func (s *AdminService) BulkDeleteAdmins(actor *model.User, ids []int) (int, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return 0, ErrOnlySuperAdmin
	}
	changed := 0
	var firstErr error
	for _, id := range ids {
		if id == actor.Id {
			continue
		}
		target := &model.User{}
		if err := database.GetDB().Where("id = ?", id).First(target).Error; err != nil {
			continue
		}
		if target.IsSuperAdmin || target.Deleted {
			continue
		}
		if err := s.DeleteAdmin(actor, id); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		changed++
	}
	return changed, firstErr
}

// --- permission profiles ---

func (s *AdminService) ListProfiles(actor *model.User) ([]model.PermissionProfile, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return nil, ErrOnlySuperAdmin
	}
	var rows []model.PermissionProfile
	return rows, database.GetDB().Order("id ASC").Find(&rows).Error
}

type ProfileInput struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	ClientScope string   `json:"clientScope"`
}

func (s *AdminService) CreateProfile(actor *model.User, in ProfileInput) (*model.PermissionProfile, error) {
	if actor == nil || !actor.IsSuperAdmin {
		return nil, ErrOnlySuperAdmin
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, fmt.Errorf("profile name is required")
	}
	p := &model.PermissionProfile{
		Name: in.Name, Permissions: model.PermissionsFromSlugs(in.Permissions),
		ClientScope: model.NormalizeClientScope(in.ClientScope),
	}
	if err := database.GetDB().Create(p).Error; err != nil {
		return nil, ErrProfileNameTaken
	}
	return p, nil
}

func (s *AdminService) UpdateProfile(actor *model.User, id int, in ProfileInput) error {
	if actor == nil || !actor.IsSuperAdmin {
		return ErrOnlySuperAdmin
	}
	p := &model.PermissionProfile{}
	if err := database.GetDB().Where("id = ?", id).First(p).Error; err != nil {
		return ErrProfileNotFound
	}
	return database.GetDB().Model(&model.PermissionProfile{}).Where("id = ?", id).Updates(map[string]any{
		"name": in.Name, "permissions": int64(model.PermissionsFromSlugs(in.Permissions)),
		"client_scope": model.NormalizeClientScope(in.ClientScope),
	}).Error
}

func (s *AdminService) DeleteProfile(actor *model.User, id int) error {
	if actor == nil || !actor.IsSuperAdmin {
		return ErrOnlySuperAdmin
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("profile_id = ?", id).Update("profile_id", 0).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&model.PermissionProfile{}).Error
	})
}
