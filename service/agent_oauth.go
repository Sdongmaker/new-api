package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

const (
	AgentOAuthFlowPurposeStart  = "agent_oauth_start"
	AgentOAuthFlowPurposeTicket = "agent_oauth_ticket"
	AgentOAuthStartTTL          = 10 * time.Minute
	AgentOAuthTicketTTL         = 60 * time.Second
)

var (
	ErrAgentOAuthDisabled          = errors.New("Third-party login is disabled on this site")
	ErrAgentOAuthProviderInvalid   = errors.New("Unknown OAuth provider")
	ErrAgentOAuthEmailUnverified   = errors.New("Your OAuth account email is not verified")
	ErrAgentOAuthAlreadyBoundSelf  = errors.New("This provider is already bound to your account")
	ErrAgentOAuthDomainMismatch    = errors.New("This third-party account is linked to another site and cannot sign in here")
	ErrAgentOAuthTargetUnavailable = errors.New("Agent site is unavailable")
)

type AgentOAuthStartPayload struct {
	TargetAgentID   int64                        `json:"target_agent_id"`
	TargetHost      string                       `json:"target_host"`
	CodeVerifier    string                       `json:"code_verifier"`
	Nonce           string                       `json:"nonce"`
	SessionIdentity *AuthIdentity                `json:"session_identity,omitempty"`
	Authorization   *model.AuthFlowAuthorization `json:"authorization,omitempty"`
	Verification    *OAuthVerificationFlow       `json:"verification,omitempty"`
}

type AgentOAuthTicketPayload struct {
	TargetAgentID          int64                  `json:"target_agent_id"`
	TargetHost             string                 `json:"target_host"`
	Intent                 string                 `json:"intent"`
	UserID                 int                    `json:"user_id,omitempty"`
	SessionID              string                 `json:"session_id,omitempty"`
	AuthVersion            int64                  `json:"auth_version,omitempty"`
	ProviderSlug           string                 `json:"provider_slug"`
	ProviderName           string                 `json:"provider_name,omitempty"`
	Verification           *OAuthVerificationFlow `json:"verification,omitempty"`
	VerifiedProviderUserID string                 `json:"verified_provider_user_id,omitempty"`
	NotificationWarning    bool                   `json:"notification_warning,omitempty"`
	ErrorCode              string                 `json:"error_code,omitempty"`
	ErrorMessage           string                 `json:"error_message,omitempty"`
	ErrorParams            map[string]any         `json:"error_params,omitempty"`
	ErrorStatus            int                    `json:"error_status,omitempty"`
}

// LookupEnabledAgentOAuthProvider returns the enabled custom generic OAuth provider
// registered under slug. Built-in providers are intentionally excluded.
func LookupEnabledAgentOAuthProvider(slug string) (*oauth.GenericOAuthProvider, error) {
	cleaned := strings.TrimSpace(slug)
	if cleaned == "" {
		return nil, ErrAgentOAuthProviderInvalid
	}
	provider := oauth.GetProvider(cleaned)
	generic, ok := provider.(*oauth.GenericOAuthProvider)
	if !ok || generic == nil || !generic.IsEnabled() {
		return nil, ErrAgentOAuthProviderInvalid
	}
	return generic, nil
}

// ResolveActiveAgentForOAuth re-queries the authoritative agent row and its
// ancestor chain directly from the database (Fail-Close on inactive/disabled
// ancestors, global kill switch, or per-agent toggle off).
func ResolveActiveAgentForOAuth(agentID int64) (*model.Agent, []*model.Agent, string, error) {
	if !agent_setting.OAuthEnabled() {
		return nil, nil, "", ErrAgentOAuthDisabled
	}
	if agentID <= 0 || model.DB == nil {
		return nil, nil, "", ErrAgentOAuthTargetUnavailable
	}
	agent, err := model.GetAgentByID(agentID)
	if err != nil || agent == nil {
		return nil, nil, "", ErrAgentOAuthTargetUnavailable
	}
	chain, err := model.GetAgentAncestorChain(model.DB, agent.ID)
	if err != nil || len(chain) == 0 {
		return nil, nil, "", ErrAgentOAuthTargetUnavailable
	}
	if ResolveEffectiveAgentStatus(chain) != model.AgentStatusActive {
		return nil, nil, "", ErrAgentOAuthTargetUnavailable
	}
	portalCfg := model.AgentPortalConfig(agent.PortalConfig).WithDefaults()
	if !portalCfg.EffectiveAllowOAuthLogin() {
		return nil, nil, "", ErrAgentOAuthDisabled
	}
	prefix, err := agent_setting.ValidateSubdomainPrefix(agent.SubdomainPrefix)
	if err != nil {
		return nil, nil, "", ErrAgentOAuthTargetUnavailable
	}
	return agent, chain, prefix + "." + agent_setting.RootDomain(), nil
}

// BuildAgentOAuthCallbackURL builds the exact static primary-domain broker
// callback URI registered in the upstream OAuth provider console.
func BuildAgentOAuthCallbackURL(slug string) string {
	base := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/")
	if base == "" {
		base = "https://" + agent_setting.PrimaryDomain()
	}
	return fmt.Sprintf("%s/api/agent/oauth/callback/%s", base, url.PathEscape(slug))
}

// GenerateAgentOAuthPKCE generates an RFC 7636 S256 code verifier, challenge, and OIDC nonce.
func GenerateAgentOAuthPKCE() (verifier string, challenge string, nonce string, err error) {
	verifierBytes := make([]byte, 32)
	if _, err = rand.Read(verifierBytes); err != nil {
		return "", "", "", fmt.Errorf("generate pkce verifier: %w", err)
	}
	nonceBytes := make([]byte, 16)
	if _, err = rand.Read(nonceBytes); err != nil {
		return "", "", "", fmt.Errorf("generate oauth nonce: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	nonce = base64.RawURLEncoding.EncodeToString(nonceBytes)
	return verifier, challenge, nonce, nil
}

// BuildAgentOAuthAuthorizationURL builds the upstream provider authorization URL
// using the static primary broker callback URI and PKCE S256 parameters.
func BuildAgentOAuthAuthorizationURL(provider *oauth.GenericOAuthProvider, state, codeChallenge, nonce string) (string, error) {
	cfg := provider.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.AuthorizationEndpoint) == "" || strings.TrimSpace(cfg.ClientId) == "" {
		return "", ErrAgentOAuthProviderInvalid
	}
	u, err := url.Parse(strings.TrimSpace(cfg.AuthorizationEndpoint))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", ErrAgentOAuthProviderInvalid
	}
	q := u.Query()
	q.Set("client_id", cfg.ClientId)
	q.Set("redirect_uri", BuildAgentOAuthCallbackURL(cfg.Slug))
	q.Set("response_type", "code")
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	if scopes := strings.TrimSpace(cfg.Scopes); scopes != "" {
		q.Set("scope", scopes)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExchangeAgentOAuthToken exchanges an authorization code at the custom provider's
// token endpoint with PKCE code_verifier and the exact primary broker redirect_uri.
func ExchangeAgentOAuthToken(ctx context.Context, provider *oauth.GenericOAuthProvider, code, codeVerifier, redirectURI string) (*oauth.OAuthToken, error) {
	if strings.TrimSpace(code) == "" {
		return nil, oauth.NewOAuthError(common.NewMessage("Invalid authorization code"))
	}
	cfg := provider.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.TokenEndpoint) == "" {
		return nil, ErrAgentOAuthProviderInvalid
	}

	values := url.Values{}
	values.Set("grant_type", "authorization_code")
	values.Set("code", code)
	values.Set("redirect_uri", redirectURI)
	if codeVerifier != "" {
		values.Set("code_verifier", codeVerifier)
	}

	authStyle := cfg.AuthStyle
	if authStyle == oauth.AuthStyleAutoDetect {
		authStyle = oauth.AuthStyleInParams
	}
	if authStyle == oauth.AuthStyleInParams {
		values.Set("client_id", cfg.ClientId)
		values.Set("client_secret", cfg.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenEndpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if authStyle == oauth.AuthStyleInHeader {
		credentials := base64.StdEncoding.EncodeToString([]byte(cfg.ClientId + ":" + cfg.ClientSecret))
		req.Header.Set("Authorization", "Basic "+credentials)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		logger.LogError(ctx, common.LogText("[AgentOAuth-%s] token exchange failed: %s", cfg.Slug, err.Error()))
		return nil, oauth.NewOAuthError(common.NewMessage("Unable to connect to {{provider}} server, please try again later", map[string]any{"provider": cfg.Name}))
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var tokenResponse struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
		IDToken      string `json:"id_token"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	if err := common.Unmarshal(body, &tokenResponse); err != nil {
		parsedValues, parseErr := url.ParseQuery(string(body))
		if parseErr != nil {
			return nil, oauth.NewOAuthError(common.NewMessage("Failed to obtain token from {{provider}}", map[string]any{"provider": cfg.Name}))
		}
		tokenResponse.AccessToken = parsedValues.Get("access_token")
		tokenResponse.TokenType = parsedValues.Get("token_type")
		tokenResponse.Scope = parsedValues.Get("scope")
		tokenResponse.Error = parsedValues.Get("error")
		tokenResponse.ErrorDesc = parsedValues.Get("error_description")
	}

	if tokenResponse.Error != "" || tokenResponse.AccessToken == "" {
		logger.LogWarn(ctx, common.LogText("[AgentOAuth-%s] token endpoint rejected exchange: status=%d error=%s", cfg.Slug, res.StatusCode, tokenResponse.Error))
		return nil, oauth.NewOAuthError(common.NewMessage("Failed to obtain token from {{provider}}", map[string]any{"provider": cfg.Name}))
	}

	return &oauth.OAuthToken{
		AccessToken:  tokenResponse.AccessToken,
		TokenType:    tokenResponse.TokenType,
		RefreshToken: tokenResponse.RefreshToken,
		ExpiresIn:    tokenResponse.ExpiresIn,
		Scope:        tokenResponse.Scope,
		IDToken:      tokenResponse.IDToken,
	}, nil
}

// VerifyAgentOAuthEmailVerified ensures that when a provider supplies an email
// address for new sub-user registration, email_verified is not explicitly false
// in either the ID token payload or the userinfo response.
func VerifyAgentOAuthEmailVerified(ctx context.Context, provider *oauth.GenericOAuthProvider, token *oauth.OAuthToken) error {
	if token == nil {
		return nil
	}
	if token.IDToken != "" && isIDTokenEmailExplicitlyUnverified(token.IDToken) {
		return ErrAgentOAuthEmailUnverified
	}
	cfg := provider.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.UserInfoEndpoint) == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.UserInfoEndpoint, nil)
	if err != nil {
		return err
	}
	tokenType := strings.TrimSpace(token.TokenType)
	if tokenType == "" || strings.EqualFold(tokenType, "Bearer") {
		tokenType = "Bearer"
	}
	req.Header.Set("Authorization", tokenType+" "+token.AccessToken)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 20 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return oauth.NewOAuthError(common.NewMessage("Failed to get user information"))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if isJSONEmailExplicitlyUnverified(body) {
		return ErrAgentOAuthEmailUnverified
	}
	return nil
}

func isIDTokenEmailExplicitlyUnverified(idToken string) bool {
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	return isJSONEmailExplicitlyUnverified(decoded)
}

func isJSONEmailExplicitlyUnverified(raw []byte) bool {
	res := gjson.GetBytes(raw, "email_verified")
	if !res.Exists() {
		return false
	}
	if res.Type == gjson.False {
		return true
	}
	if res.Type == gjson.String && strings.EqualFold(strings.TrimSpace(res.String()), "false") {
		return true
	}
	return false
}

// BindAgentOAuthAccountTx atomically validates the initiator's active session,
// checks neither the user nor the external subject is already bound for this
// provider, and inserts the user_oauth_bindings row.
func BindAgentOAuthAccountTx(identity AuthIdentity, providerID int, providerUserID string) error {
	providerUserID = strings.TrimSpace(providerUserID)
	if providerID <= 0 || providerUserID == "" || len(providerUserID) > 256 {
		return model.ErrAccountBindingChanged
	}
	return model.DB.Transaction(func(tx *gorm.DB) error {
		if err := model.ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		var selfCount int64
		if err := tx.Model(&model.UserOAuthBinding{}).
			Where("user_id = ? AND provider_id = ?", identity.UserID, providerID).
			Count(&selfCount).Error; err != nil {
			return err
		}
		if selfCount > 0 {
			return ErrAgentOAuthAlreadyBoundSelf
		}
		var takenCount int64
		if err := tx.Model(&model.UserOAuthBinding{}).
			Where("provider_id = ? AND provider_user_id = ?", providerID, providerUserID).
			Count(&takenCount).Error; err != nil {
			return err
		}
		if takenCount > 0 {
			return model.ErrExternalIdentityAlreadyClaimed
		}
		if err := model.CreateUserOAuthBindingWithTx(tx, &model.UserOAuthBinding{
			UserId:         identity.UserID,
			ProviderId:     providerID,
			ProviderUserId: providerUserID,
		}); err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "already bound") {
				return model.ErrExternalIdentityAlreadyClaimed
			}
			return err
		}
		return nil
	})
}
