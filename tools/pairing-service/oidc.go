package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OIDC runs the authorization code flow with PKCE against the provider
// (Pocket ID or any other OpenID Connect provider).
//
// The ID token comes straight from the provider's token endpoint over TLS,
// so (as OpenID Connect Core 3.1.3.7 allows for this flow) its claims are
// trusted without checking the signature; issuer, audience, expiry and nonce
// are still checked.
type OIDC struct {
	cfg         OIDCConfig
	redirectURI string
	client      *http.Client

	mu        sync.Mutex
	discovery *discoveryDocument
}

type discoveryDocument struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

// Identity is the signed-in user.
type Identity struct {
	Subject string
	Name    string
	Email   string
	Groups  []string
}

func newOIDC(cfg OIDCConfig, redirectURI string) *OIDC {
	return &OIDC{cfg: cfg, redirectURI: redirectURI, client: &http.Client{Timeout: 15 * time.Second}}
}

func (o *OIDC) document() (*discoveryDocument, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.discovery != nil {
		return o.discovery, nil
	}
	resp, err := o.client.Get(o.cfg.Issuer + "/.well-known/openid-configuration")
	if err != nil {
		return nil, fmt.Errorf("OIDC provider unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC discovery: HTTP %d", resp.StatusCode)
	}
	doc := &discoveryDocument{}
	if err := json.NewDecoder(resp.Body).Decode(doc); err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	if strings.TrimRight(doc.Issuer, "/") != o.cfg.Issuer {
		return nil, fmt.Errorf("OIDC discovery: issuer is %q, expected %q", doc.Issuer, o.cfg.Issuer)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return nil, errors.New("OIDC discovery: endpoints missing")
	}
	o.discovery = doc
	return doc, nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthURL is where the browser signs in.
func (o *OIDC) AuthURL(state, nonce, verifier string) (string, error) {
	doc, err := o.document()
	if err != nil {
		return "", err
	}
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {o.cfg.ClientID},
		"redirect_uri":          {o.redirectURI},
		"scope":                 {strings.Join(o.cfg.Scopes, " ")},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	separator := "?"
	if strings.Contains(doc.AuthorizationEndpoint, "?") {
		separator = "&"
	}
	return doc.AuthorizationEndpoint + separator + query.Encode(), nil
}

// Exchange trades the code for tokens and returns who signed in.
func (o *OIDC) Exchange(code, nonce, verifier string) (*Identity, error) {
	doc, err := o.document()
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {o.redirectURI},
		"client_id":     {o.cfg.ClientID},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequest(http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if o.cfg.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(o.cfg.ClientID), url.QueryEscape(o.cfg.ClientSecret))
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OIDC token endpoint unreachable: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC token endpoint: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var tokens struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(data, &tokens); err != nil || tokens.IDToken == "" {
		return nil, errors.New("OIDC token endpoint sent no ID token")
	}

	claims, err := decodeJWTPayload(tokens.IDToken)
	if err != nil {
		return nil, err
	}
	if iss, _ := claims["iss"].(string); strings.TrimRight(iss, "/") != o.cfg.Issuer {
		return nil, errors.New("ID token from another issuer")
	}
	if !audienceContains(claims["aud"], o.cfg.ClientID) {
		return nil, errors.New("ID token for another client")
	}
	if exp, ok := claims["exp"].(float64); !ok || time.Now().After(time.Unix(int64(exp), 0).Add(time.Minute)) {
		return nil, errors.New("ID token expired")
	}
	if got, _ := claims["nonce"].(string); got != nonce {
		return nil, errors.New("ID token nonce does not match")
	}

	identity := identityFromClaims(claims)
	// Some providers only put groups and e-mail into userinfo.
	if doc.UserinfoEndpoint != "" && tokens.AccessToken != "" && (len(identity.Groups) == 0 || identity.Email == "") {
		if extra, err := o.userinfo(doc.UserinfoEndpoint, tokens.AccessToken); err == nil {
			if sub, _ := extra["sub"].(string); sub == identity.Subject {
				more := identityFromClaims(extra)
				if len(identity.Groups) == 0 {
					identity.Groups = more.Groups
				}
				if identity.Email == "" {
					identity.Email = more.Email
				}
			}
		}
	}
	if identity.Subject == "" {
		return nil, errors.New("ID token without subject")
	}
	return identity, nil
}

func (o *OIDC) userinfo(endpoint, accessToken string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo: HTTP %d", resp.StatusCode)
	}
	claims := map[string]any{}
	return claims, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&claims)
}

// Allowed says whether this user may pair devices.
func (o *OIDC) Allowed(id *Identity) bool {
	c := o.cfg
	if len(c.AllowedSubjects) == 0 && len(c.AllowedEmails) == 0 && len(c.AllowedGroups) == 0 {
		return true
	}
	for _, s := range c.AllowedSubjects {
		if s == id.Subject {
			return true
		}
	}
	for _, e := range c.AllowedEmails {
		if id.Email != "" && strings.EqualFold(e, id.Email) {
			return true
		}
	}
	for _, g := range c.AllowedGroups {
		for _, have := range id.Groups {
			if g == have {
				return true
			}
		}
	}
	return false
}

func decodeJWTPayload(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("ID token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	claims := map[string]any{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	return claims, nil
}

func audienceContains(aud any, clientID string) bool {
	switch value := aud.(type) {
	case string:
		return value == clientID
	case []any:
		for _, item := range value {
			if s, _ := item.(string); s == clientID {
				return true
			}
		}
	}
	return false
}

func identityFromClaims(claims map[string]any) *Identity {
	id := &Identity{}
	id.Subject, _ = claims["sub"].(string)
	id.Email, _ = claims["email"].(string)
	for _, key := range []string{"preferred_username", "name", "email"} {
		if value, _ := claims[key].(string); value != "" {
			id.Name = value
			break
		}
	}
	if groups, ok := claims["groups"].([]any); ok {
		for _, g := range groups {
			if s, ok := g.(string); ok {
				id.Groups = append(id.Groups, s)
			}
		}
	}
	return id
}
