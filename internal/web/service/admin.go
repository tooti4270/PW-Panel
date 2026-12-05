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
	err := database.GetDB().Order("id ASC").Find(&users).Error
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
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		_ = tx.Where("user_id = ?", id).Delete(&model.ResellerProfile{}).Error
		_ = tx.Where("user_id = ?", id).Delete(&model.InboundAccess{}).Error
		return tx.Where("id = ?", id).Delete(&model.User{}).Error
	})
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
