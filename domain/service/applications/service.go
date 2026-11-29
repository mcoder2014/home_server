package applications

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/model"
	repository "github.com/mcoder2014/home_server/domain/repository/applications"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	"github.com/mcoder2014/home_server/domain/service/passport"
	appErrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"github.com/sirupsen/logrus"
)

const (
	ScopeWebCommentsRead  = "web-comments:read"
	ScopeWebCommentsWrite = "web-comments:write"
	ScopeWebProjectsRead  = "web-projects:read"
	ScopeWebProjectsWrite = "web-projects:write"
	ScopeLibraryRead      = "library:read"
	ScopeLibraryWrite     = "library:write"
	ScopeWebDAVRead       = "webdav:read"
	ScopeWebDAVWrite      = "webdav:write"
	ScopeManualsRead      = "manuals:read"
	ScopeManualsWrite     = "manuals:write"
	ScopeFilesRead        = "files:read"
	ScopeFilesWrite       = "files:write"
	ScopeBlogsImport      = "blogs:import"

	StatusEnabledName  = "enabled"
	StatusDisabledName = "disabled"
	StatusRevokedName  = "revoked"

	defaultListLimit    = 20
	maximumListLimit    = 100
	cleanupBatchLimit   = 100
	maxNameRunes        = 128
	maxDescriptionRunes = 2000
)

var orderedScopes = []string{
	ScopeWebCommentsRead, ScopeWebCommentsWrite,
	ScopeWebProjectsRead,
	ScopeWebProjectsWrite,
	ScopeLibraryRead,
	ScopeLibraryWrite,
	ScopeWebDAVRead,
	ScopeWebDAVWrite,
	ScopeManualsRead,
	ScopeManualsWrite,
	ScopeFilesRead,
	ScopeFilesWrite,
	ScopeBlogsImport,
}

var readForWrite = map[string]string{
	ScopeWebCommentsWrite: ScopeWebCommentsRead,
	ScopeWebProjectsWrite: ScopeWebProjectsRead,
	ScopeLibraryWrite:     ScopeLibraryRead,
	ScopeWebDAVWrite:      ScopeWebDAVRead,
	ScopeManualsWrite:     ScopeManualsRead,
	ScopeFilesWrite:       ScopeFilesRead,
}

type Repository interface {
	Create(ctx context.Context, application *model.Application, maxActive int) error
	ListOwned(ctx context.Context, ownerUserID, cursor int64, limit int) ([]*model.Application, error)
	GetOwned(ctx context.Context, ownerUserID, applicationID int64) (*model.Application, error)
	GetByAccessKey(ctx context.Context, accessKey string) (*model.Application, error)
	GetByID(ctx context.Context, applicationID int64) (*model.Application, error)
	UpdateOwned(ctx context.Context, application *model.Application, expectedRevision int64) (bool, error)
	StoreIssuedToken(ctx context.Context, application *model.Application, token *model.ApplicationAccessToken, now time.Time) error
	GetTokenByDigest(ctx context.Context, digest []byte) (*model.ApplicationAccessToken, error)
	CleanupExpiredTokens(ctx context.Context, before time.Time, limit int) error
}

type Options struct {
	TokenTTL               time.Duration
	DefaultCredentialTTL   time.Duration
	MaxCredentialTTL       time.Duration
	MaxApplicationsPerUser int
}

type CreateInput struct {
	Name          string
	Description   string
	Scopes        []string
	ExpiresInDays *int
}

type UpdateInput struct {
	Name          *string
	Description   *string
	Scopes        *[]string
	ExpiresInDays *int
	Status        *string
}

type IssuedToken struct {
	AccessToken string
	ExpiresIn   int
	Scopes      []string
}

type Service struct {
	repository Repository
	options    Options
	now        func() time.Time
	random     io.Reader
	userExists func(context.Context, int64) bool
}

func NewService(repo Repository, options Options) *Service {
	service := &Service{
		repository: repo,
		options:    options,
		now:        time.Now,
		random:     rand.Reader,
		userExists: func(_ context.Context, userID int64) bool {
			user, err := passport.GetMockData().GetByID(userID)
			return err == nil && user != nil
		},
	}
	return service
}

// Create 校验应用信息和所有者权限，生成 AK/SK 并按数量配额保存应用；SK 仅持久化摘要，明文随创建结果返回。
func (s *Service) Create(ctx context.Context, ownerUserID int64, input CreateInput, authVersions ...int64) (*model.Application, string, error) {
	if ownerUserID <= 0 {
		return nil, "", appErrors.ErrUnauthorized
	}
	options := s.runtimeOptions()
	name, description, scopes, ttl, err := s.validateCreate(input, options)
	if err != nil {
		return nil, "", err
	}
	if _, err := accounts.CheckApplicationOwner(ctx, ownerUserID, scopes); err != nil {
		return nil, "", err
	}
	accessKey, err := s.generateCredential("ak_cq_", 16)
	if err != nil {
		return nil, "", fmt.Errorf("generate access key: %w", appErrors.ErrDependency)
	}
	secretKey, err := s.generateCredential("sk_cq_", 32)
	if err != nil {
		return nil, "", fmt.Errorf("generate secret key: %w", appErrors.ErrDependency)
	}
	now := s.now().UTC()
	digest := sha256.Sum256([]byte(secretKey))
	application := &model.Application{
		OwnerUserID: ownerUserID, Name: name, Description: description, AccessKey: accessKey,
		SecretDigest: digest[:], Scopes: scopes, Status: model.ApplicationStatusEnabled,
		Revision: 1, SecretVersion: 1, ExpiresAt: now.Add(ttl), CreateTime: now, UpdateTime: now,
	}
	if len(authVersions) > 0 {
		application.ActorAuthVersion = authVersions[0]
	}
	if err := s.repository.Create(ctx, application, options.MaxApplicationsPerUser); err != nil {
		return nil, "", normalizeRepositoryError(err)
	}
	logApplicationChange(ownerUserID, application.ID, "create")
	return application, secretKey, nil
}

func (s *Service) List(ctx context.Context, ownerUserID, cursor int64, limit int) ([]*model.Application, bool, error) {
	if ownerUserID <= 0 || cursor < 0 {
		return nil, false, appErrors.ErrInvalid
	}
	if limit == 0 {
		limit = defaultListLimit
	}
	if limit < 1 || limit > maximumListLimit {
		return nil, false, appErrors.ErrInvalid
	}
	items, err := s.repository.ListOwned(ctx, ownerUserID, cursor, limit+1)
	if err != nil {
		return nil, false, normalizeRepositoryError(err)
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}

func (s *Service) Get(ctx context.Context, ownerUserID, applicationID int64) (*model.Application, error) {
	if ownerUserID <= 0 || applicationID <= 0 {
		return nil, appErrors.ErrInvalid
	}
	application, err := s.repository.GetOwned(ctx, ownerUserID, applicationID)
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if application == nil {
		return nil, appErrors.ErrNotFound
	}
	return application, nil
}

// Update 校验所有者、修订号与修改后的授权范围，再保存应用资料及新修订号，使旧令牌快照失效。
func (s *Service) Update(ctx context.Context, ownerUserID, applicationID, revision int64, input UpdateInput, authVersions ...int64) (*model.Application, error) {
	application, err := s.Get(ctx, ownerUserID, applicationID)
	if err != nil {
		return nil, err
	}
	if application.Status == model.ApplicationStatusRevoked {
		return nil, appErrors.ErrConflict
	}
	if revision <= 0 || application.Revision != revision {
		return nil, appErrors.ErrConflict
	}
	if err := s.applyUpdate(application, input, s.runtimeOptions()); err != nil {
		return nil, err
	}
	if _, err := accounts.CheckApplicationOwner(ctx, ownerUserID, application.Scopes); err != nil {
		return nil, err
	}
	if len(authVersions) > 0 {
		application.ActorAuthVersion = authVersions[0]
	}
	application.Revision++
	application.UpdateTime = s.now().UTC()
	updated, err := s.repository.UpdateOwned(ctx, application, revision)
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if !updated {
		return nil, appErrors.ErrConflict
	}
	logApplicationChange(ownerUserID, application.ID, "update")
	return application, nil
}

// Rotate 按预期修订号更换应用 SK 摘要并增加密钥版本，成功后返回新 SK 明文，旧密钥和令牌随之失效。
func (s *Service) Rotate(ctx context.Context, ownerUserID, applicationID, revision int64, authVersions ...int64) (*model.Application, string, error) {
	application, err := s.Get(ctx, ownerUserID, applicationID)
	if err != nil {
		return nil, "", err
	}
	if application.Status == model.ApplicationStatusRevoked || revision <= 0 || application.Revision != revision {
		return nil, "", appErrors.ErrConflict
	}
	secretKey, err := s.generateCredential("sk_cq_", 32)
	if err != nil {
		return nil, "", fmt.Errorf("generate secret key: %w", appErrors.ErrDependency)
	}
	digest := sha256.Sum256([]byte(secretKey))
	if len(authVersions) > 0 {
		application.ActorAuthVersion = authVersions[0]
	}
	application.SecretDigest = digest[:]
	application.SecretVersion++
	application.Revision++
	application.UpdateTime = s.now().UTC()
	updated, err := s.repository.UpdateOwned(ctx, application, revision)
	if err != nil {
		return nil, "", normalizeRepositoryError(err)
	}
	if !updated {
		return nil, "", appErrors.ErrConflict
	}
	logApplicationChange(ownerUserID, application.ID, "rotate")
	return application, secretKey, nil
}

// Revoke 按所有者和修订号永久撤销应用，释放活跃名额，并增加修订号使已有令牌失效。
func (s *Service) Revoke(ctx context.Context, ownerUserID, applicationID, revision int64, authVersions ...int64) (*model.Application, error) {
	application, err := s.Get(ctx, ownerUserID, applicationID)
	if err != nil {
		return nil, err
	}
	if application.Status == model.ApplicationStatusRevoked || revision <= 0 || application.Revision != revision {
		return nil, appErrors.ErrConflict
	}
	if len(authVersions) > 0 {
		application.ActorAuthVersion = authVersions[0]
	}
	application.Status = model.ApplicationStatusRevoked
	application.ActiveSlot = nil
	application.Revision++
	application.UpdateTime = s.now().UTC()
	updated, err := s.repository.UpdateOwned(ctx, application, revision)
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if !updated {
		return nil, appErrors.ErrConflict
	}
	logApplicationChange(ownerUserID, application.ID, "revoke")
	return application, nil
}

// IssueToken 验证 AK/SK、应用状态和所有者权限，保存带授权快照的短期令牌摘要，并尝试清理过期令牌。
func (s *Service) IssueToken(ctx context.Context, accessKey, secretKey string) (*IssuedToken, error) {
	if !validCredential(accessKey, "ak_cq_", 16) || !validCredential(secretKey, "sk_cq_", 32) {
		return nil, appErrors.ErrUnauthorized
	}
	application, err := s.repository.GetByAccessKey(ctx, accessKey)
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if application == nil {
		return nil, appErrors.ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(secretKey))
	if subtle.ConstantTimeCompare(application.SecretDigest, digest[:]) != 1 || !s.applicationCanAuthenticate(ctx, application) {
		return nil, appErrors.ErrUnauthorized
	}
	if _, err := s.authenticationOwner(ctx, application); err != nil {
		return nil, err
	}
	options := s.runtimeOptions()
	rawToken, err := s.generateCredential("at_cq_", 32)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", appErrors.ErrDependency)
	}
	now := s.now().UTC()
	expiresAt := now.Add(options.TokenTTL)
	if application.ExpiresAt.Before(expiresAt) {
		expiresAt = application.ExpiresAt
	}
	tokenDigest := sha256.Sum256([]byte(rawToken))
	token := &model.ApplicationAccessToken{
		ApplicationID: application.ID, TokenDigest: tokenDigest[:], SecretVersion: application.SecretVersion,
		ApplicationRevision: application.Revision, ScopeSnapshot: append([]string(nil), application.Scopes...),
		ExpiredAt: expiresAt, CreateTime: now,
	}
	if err := s.repository.StoreIssuedToken(ctx, application, token, now); err != nil {
		if errors.Is(err, appErrors.ErrUnauthorized) {
			return nil, appErrors.ErrUnauthorized
		}
		return nil, normalizeRepositoryError(err)
	}
	_ = s.repository.CleanupExpiredTokens(ctx, now, cleanupBatchLimit)
	return &IssuedToken{AccessToken: rawToken, ExpiresIn: int(expiresAt.Sub(now) / time.Second), Scopes: append([]string(nil), application.Scopes...)}, nil
}

// AuthenticateToken 校验令牌有效期及应用的密钥版本、修订号和授权范围，构造保留原快照的应用身份。
func (s *Service) AuthenticateToken(ctx context.Context, rawToken string) (*utils.Principal, error) {
	if !validCredential(rawToken, "at_cq_", 32) {
		return nil, appErrors.ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(rawToken))
	token, err := s.repository.GetTokenByDigest(ctx, digest[:])
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if token == nil || !token.ExpiredAt.After(s.now().UTC()) {
		return nil, appErrors.ErrUnauthorized
	}
	application, err := s.repository.GetByID(ctx, token.ApplicationID)
	if err != nil {
		return nil, normalizeRepositoryError(err)
	}
	if application == nil || token.SecretVersion != application.SecretVersion || token.ApplicationRevision != application.Revision || !sameScopes(token.ScopeSnapshot, application.Scopes) || !s.applicationCanAuthenticate(ctx, application) {
		return nil, appErrors.ErrUnauthorized
	}
	version, err := s.authenticationOwner(ctx, application)
	if err != nil {
		return nil, err
	}
	return &utils.Principal{Kind: "application", UserID: application.OwnerUserID, ApplicationID: application.ID, ApplicationRevision: token.ApplicationRevision, SecretVersion: token.SecretVersion, TokenExpiresAt: token.ExpiredAt, Scopes: append([]string(nil), token.ScopeSnapshot...), AuthVersion: version}, nil
}

// validateCreate 规范化应用文本与授权范围，按给定配置快照或当前配置确定并限制凭据有效期。
func (s *Service) validateCreate(input CreateInput, snapshots ...Options) (string, string, []string, time.Duration, error) {
	name, description, err := validateText(input.Name, input.Description)
	if err != nil {
		return "", "", nil, 0, err
	}
	scopes, err := normalizeScopes(input.Scopes, true)
	if err != nil {
		return "", "", nil, 0, err
	}
	options := s.runtimeOptions()
	if len(snapshots) > 0 {
		options = snapshots[0]
	}
	ttl := options.DefaultCredentialTTL
	if input.ExpiresInDays != nil {
		maxDays := int(options.MaxCredentialTTL / (24 * time.Hour))
		if *input.ExpiresInDays < 1 || *input.ExpiresInDays > maxDays {
			return "", "", nil, 0, appErrors.ErrInvalid
		}
		ttl = time.Duration(*input.ExpiresInDays) * 24 * time.Hour
	}
	if ttl <= 0 || ttl > options.MaxCredentialTTL {
		return "", "", nil, 0, appErrors.ErrInvalid
	}
	return name, description, scopes, ttl, nil
}

// applyUpdate 将显式更新项应用到内存中的应用记录，校验文本、范围、有效期及启停状态，不执行持久化。
func (s *Service) applyUpdate(application *model.Application, input UpdateInput, snapshots ...Options) error {
	options := s.runtimeOptions()
	if len(snapshots) > 0 {
		options = snapshots[0]
	}
	if input.Name == nil && input.Description == nil && input.Scopes == nil && input.ExpiresInDays == nil && input.Status == nil {
		return appErrors.ErrInvalid
	}
	name, description := application.Name, application.Description
	if input.Name != nil {
		name = *input.Name
	}
	if input.Description != nil {
		description = *input.Description
	}
	var err error
	application.Name, application.Description, err = validateText(name, description)
	if err != nil {
		return err
	}
	if input.Scopes != nil {
		application.Scopes, err = normalizeScopes(*input.Scopes, false)
		if err != nil {
			return err
		}
	}
	if input.ExpiresInDays != nil {
		maxDays := int(options.MaxCredentialTTL / (24 * time.Hour))
		if *input.ExpiresInDays < 1 || *input.ExpiresInDays > maxDays {
			return appErrors.ErrInvalid
		}
		ttl := time.Duration(*input.ExpiresInDays) * 24 * time.Hour
		application.ExpiresAt = s.now().UTC().Add(ttl)
	}
	if input.Status != nil {
		switch *input.Status {
		case StatusEnabledName:
			application.Status = model.ApplicationStatusEnabled
		case StatusDisabledName:
			application.Status = model.ApplicationStatusDisabled
		default:
			return appErrors.ErrInvalid
		}
	}
	return nil
}

func (s *Service) applicationCanAuthenticate(ctx context.Context, application *model.Application) bool {
	now := s.now().UTC()
	return application.Status == model.ApplicationStatusEnabled && application.ExpiresAt.After(now) && (accounts.DatabaseMode() || s.userExists(ctx, application.OwnerUserID))
}

func (s *Service) runtimeOptions() Options {
	options := s.options
	if config.Global().ConfigSource == "database" {
		current := config.Runtime().Auth
		options.TokenTTL = time.Duration(current.TokenTTLSeconds) * time.Second
		options.DefaultCredentialTTL = time.Duration(current.DefaultCredentialTTLDays) * 24 * time.Hour
		options.MaxCredentialTTL = time.Duration(current.MaxCredentialTTLDays) * 24 * time.Hour
		options.MaxApplicationsPerUser = current.MaxApplicationsPerUser
	}
	return options
}

func (s *Service) authenticationOwner(ctx context.Context, application *model.Application) (int64, error) {
	if !accounts.DatabaseMode() {
		return 0, nil
	}
	enabled, err := accounts.ModuleEnabled(ctx, "auth")
	if err != nil {
		return 0, err
	}
	if !enabled {
		return 0, appErrors.ErrUnauthorized
	}
	user, err := accounts.CheckApplicationOwner(ctx, application.OwnerUserID, application.Scopes)
	if err != nil {
		if errors.Is(err, appErrors.ErrForbidden) || errors.Is(err, appErrors.ErrUnauthorized) {
			return 0, appErrors.ErrUnauthorized
		}
		return 0, err
	}
	return user.AuthVersion, nil
}

func (s *Service) generateCredential(prefix string, byteCount int) (string, error) {
	random := make([]byte, byteCount)
	if _, err := io.ReadFull(s.random, random); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(random), nil
}

func validCredential(value, prefix string, byteCount int) bool {
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, prefix))
	return err == nil && len(decoded) == byteCount && len(value) == len(prefix)+base64.RawURLEncoding.EncodedLen(byteCount)
}

func validateText(name, description string) (string, string, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxNameRunes || !utf8.ValidString(description) || utf8.RuneCountInString(description) > maxDescriptionRunes {
		return "", "", appErrors.ErrInvalid
	}
	return name, description, nil
}

// normalizeScopes 拒绝未知范围、去重并按固定顺序输出，写权限自动补齐读权限；新建时可使用默认网页读权限。
func normalizeScopes(scopes []string, useDefault bool) ([]string, error) {
	if scopes == nil && useDefault {
		return []string{ScopeWebProjectsRead}, nil
	}
	allowed := make(map[string]bool, len(orderedScopes))
	for _, scope := range orderedScopes {
		allowed[scope] = true
	}
	selected := make(map[string]bool, len(scopes)+3)
	for _, scope := range scopes {
		if !allowed[scope] {
			return nil, appErrors.ErrInvalid
		}
		selected[scope] = true
		if readScope := readForWrite[scope]; readScope != "" {
			selected[readScope] = true
		}
	}
	result := make([]string, 0, len(selected))
	for _, scope := range orderedScopes {
		if selected[scope] {
			result = append(result, scope)
		}
	}
	return result, nil
}

func sameScopes(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy, rightCopy := append([]string(nil), left...), append([]string(nil), right...)
	sort.Strings(leftCopy)
	sort.Strings(rightCopy)
	for index := range leftCopy {
		if leftCopy[index] != rightCopy[index] {
			return false
		}
	}
	return true
}

func normalizeRepositoryError(err error) error {
	if err == nil {
		return nil
	}
	var apiError *appErrors.APIError
	if errors.As(err, &apiError) {
		return err
	}
	if errors.Is(err, appErrors.ErrRateLimited) || errors.Is(err, appErrors.ErrConflict) {
		return err
	}
	return fmt.Errorf("application repository: %w", appErrors.ErrDependency)
}

func logApplicationChange(ownerUserID, applicationID int64, action string) {
	logrus.WithFields(logrus.Fields{
		"event": "application_credential_change", "owner_user_id": ownerUserID,
		"application_id": applicationID, "action": action, "result": "success",
	}).Info("application credential changed")
}

var (
	defaultService *Service
	defaultLock    sync.RWMutex
)

// Init 填充应用凭据的默认有效期和数量上限，拒绝越界配置后替换默认应用服务实例。
func Init(conf config.AuthConfig) error {
	if conf.TokenTTLSeconds < 0 || conf.DefaultCredentialTTLDays < 0 || conf.MaxCredentialTTLDays < 0 || conf.MaxApplicationsPerUser < 0 {
		return fmt.Errorf("invalid auth application limits")
	}
	if conf.TokenTTLSeconds == 0 {
		conf.TokenTTLSeconds = 900
	}
	if conf.DefaultCredentialTTLDays == 0 {
		conf.DefaultCredentialTTLDays = 90
	}
	if conf.MaxCredentialTTLDays == 0 {
		conf.MaxCredentialTTLDays = 365
	}
	if conf.MaxApplicationsPerUser == 0 {
		conf.MaxApplicationsPerUser = 20
	}
	if conf.TokenTTLSeconds > 3600 || conf.DefaultCredentialTTLDays > 3650 || conf.MaxCredentialTTLDays > 3650 || conf.MaxApplicationsPerUser > 100 {
		return fmt.Errorf("invalid auth application limits")
	}
	options := Options{
		TokenTTL:               time.Duration(conf.TokenTTLSeconds) * time.Second,
		DefaultCredentialTTL:   time.Duration(conf.DefaultCredentialTTLDays) * 24 * time.Hour,
		MaxCredentialTTL:       time.Duration(conf.MaxCredentialTTLDays) * 24 * time.Hour,
		MaxApplicationsPerUser: conf.MaxApplicationsPerUser,
	}
	if options.TokenTTL <= 0 || options.DefaultCredentialTTL <= 0 || options.MaxCredentialTTL <= 0 || options.DefaultCredentialTTL > options.MaxCredentialTTL || options.MaxApplicationsPerUser <= 0 {
		return fmt.Errorf("invalid auth application limits")
	}
	defaultLock.Lock()
	defaultService = NewService(&repository.Repository{}, options)
	defaultLock.Unlock()
	return nil
}

func Default() *Service {
	defaultLock.RLock()
	service := defaultService
	defaultLock.RUnlock()
	return service
}

func AuthenticateToken(ctx context.Context, rawToken string) (*utils.Principal, error) {
	service := Default()
	if service == nil {
		return nil, appErrors.ErrUnauthorized
	}
	return service.AuthenticateToken(ctx, rawToken)
}
