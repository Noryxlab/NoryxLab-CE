package keycloak

import (
	"bytes"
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

type Config struct {
	BaseURL       string
	Realm         string
	AdminRealm    string
	AdminUsername string
	AdminPassword string
}

type Client struct {
	baseURL       string
	realm         string
	adminRealm    string
	adminUsername string
	adminPassword string
	http          *http.Client
	membershipMu  sync.Mutex
	memberships   map[string]cachedMembership
	// Le jeton d'administration, garde jusqu'a peu avant son expiration.
	//
	// Chaque appel d'administration en demandait un nouveau - une connexion
	// par mot de passe a Keycloak avant chaque lecture. Le controle de
	// sauvegarde en enchaine plusieurs dans la meme milliseconde, et
	// Keycloak tient deux connexions reussies du meme utilisateur a moins
	// d'une seconde pour du bourrinage : il a desactive le compte soixante
	// secondes, trois nuits de suite, et la sauvegarde s'est declaree
	// incomplete faute de pouvoir compter les utilisateurs.
	//
	// Le defaut n'etait pas le reglage de Keycloak : c'etait de se
	// reconnecter a chaque appel.
	tokenMu      sync.Mutex
	token        string
	tokenExpires time.Time
}

type User struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email,omitempty"`
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
	Enabled   bool   `json:"enabled"`
	// Attributes carries what the realm does not model - for a service
	// account, who answers for it. Keycloak omits them from a list unless
	// asked, so they are read one account at a time and never in a listing.
	Attributes map[string][]string `json:"attributes,omitempty"`
}

type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Alias   string `json:"alias"`
	Enabled bool   `json:"enabled"`
}

type cachedMembership struct {
	hasOrganization bool
	expiresAt       time.Time
}

func New(cfg Config) (*Client, error) {
	base := strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("keycloak base url is required")
	}
	realm := strings.TrimSpace(cfg.Realm)
	if realm == "" {
		return nil, fmt.Errorf("keycloak realm is required")
	}
	adminRealm := strings.TrimSpace(cfg.AdminRealm)
	if adminRealm == "" {
		adminRealm = "master"
	}
	if strings.TrimSpace(cfg.AdminUsername) == "" || strings.TrimSpace(cfg.AdminPassword) == "" {
		return nil, fmt.Errorf("keycloak admin credentials are required")
	}

	return &Client{
		baseURL:       base,
		realm:         realm,
		adminRealm:    adminRealm,
		adminUsername: cfg.AdminUsername,
		adminPassword: cfg.AdminPassword,
		http:          &http.Client{Timeout: 15 * time.Second},
		memberships:   map[string]cachedMembership{},
	}, nil
}

func (c *Client) ListUsers() ([]User, error) {
	var users []User
	if err := c.adminJSON(http.MethodGet, "users?max=200&briefRepresentation=true", nil, &users); err != nil {
		return nil, err
	}
	return users, nil
}

// ListRealmRoleMembers returns everybody holding one realm role.
//
// One call for the whole role rather than one per account: asking each user
// what roles they hold is the obvious shape and it turns a screen of thirty
// people into thirty round trips to the directory.
func (c *Client) ListRealmRoleMembers(role string) ([]User, error) {
	var users []User
	path := "roles/" + url.PathEscape(strings.TrimSpace(role)) + "/users?max=200"
	if err := c.adminJSON(http.MethodGet, path, nil, &users); err != nil {
		if strings.Contains(err.Error(), "Could not find role") {
			// A role nobody holds yet does not exist in Keycloak: the platform
			// creates it when it marks its first account. Reported as an error,
			// that normal state had the caller log a 404 every minute and
			// degrade a screen - so it is reported as what it is, and the
			// caller decides whether zero members is news.
			return nil, fmt.Errorf("%w: %s", ErrRoleNotFound, strings.TrimSpace(role))
		}
		return nil, err
	}
	return users, nil
}

// ErrRoleNotFound is a realm role that does not exist, which for a role the
// platform creates on demand means nobody holds it yet.
var ErrRoleNotFound = errors.New("realm role not found")

func (c *Client) ListOrganizations() ([]Organization, error) {
	var organizations []Organization
	if err := c.adminJSON(http.MethodGet, "organizations?max=200", nil, &organizations); err != nil {
		return nil, err
	}
	return organizations, nil
}

func (c *Client) CreateOrganization(name, alias string) (Organization, error) {
	payload := Organization{Name: strings.TrimSpace(name), Alias: strings.TrimSpace(alias), Enabled: true}
	if payload.Name == "" || payload.Alias == "" {
		return Organization{}, fmt.Errorf("organization name and alias are required")
	}
	if err := c.adminJSON(http.MethodPost, "organizations", payload, nil); err != nil {
		return Organization{}, err
	}
	organizations, err := c.ListOrganizations()
	if err != nil {
		return Organization{}, err
	}
	for _, organization := range organizations {
		if strings.EqualFold(organization.Alias, payload.Alias) {
			return organization, nil
		}
	}
	return Organization{}, fmt.Errorf("created organization was not returned by keycloak")
}

// RenameOrganization changes what an organization is called, and nothing else.
//
// The alias is deliberately left alone. It is not only a slug: an owner is
// resolved by identifier *or* by alias (see the dataset owner lookup), so an
// alias that moves can orphan a resource that named it. A display name moves
// freely because nothing points at it - which is also why renaming is the
// safe half of what somebody who mistyped actually wants.
func (c *Client) RenameOrganization(organizationID, name string) (Organization, error) {
	organizationID = strings.TrimSpace(organizationID)
	name = strings.TrimSpace(name)
	if organizationID == "" || name == "" {
		return Organization{}, fmt.Errorf("organization id and name are required")
	}
	// Read first: Keycloak takes a whole representation on update, and a PUT
	// built from the new name alone would blank the alias and the enabled
	// flag - which is how a rename becomes an outage.
	var current Organization
	path := "organizations/" + url.PathEscape(organizationID)
	if err := c.adminJSON(http.MethodGet, path, nil, &current); err != nil {
		return Organization{}, err
	}
	current.Name = name
	if err := c.adminJSON(http.MethodPut, path, current, nil); err != nil {
		return Organization{}, err
	}
	return current, nil
}

func (c *Client) DeleteOrganization(organizationID string) error {
	return c.adminJSON(http.MethodDelete, "organizations/"+url.PathEscape(strings.TrimSpace(organizationID)), nil, nil)
}

// CreateUser adds an account to the realm and returns its identifier.
//
// The account is created enabled and with no credential: a password is set
// separately, so the two operations can be audited apart and so a caller that
// fails halfway leaves an account that cannot be signed into rather than one
// with a password nobody recorded.
func (c *Client) CreateUser(user User) (string, error) {
	payload := map[string]any{
		"username":      strings.TrimSpace(user.Username),
		"email":         strings.TrimSpace(user.Email),
		"firstName":     strings.TrimSpace(user.FirstName),
		"lastName":      strings.TrimSpace(user.LastName),
		"enabled":       true,
		"emailVerified": false,
	}
	if len(user.Attributes) > 0 {
		payload["attributes"] = user.Attributes
	}
	if err := c.adminJSON(http.MethodPost, "users", payload, nil); err != nil {
		return "", err
	}
	// Keycloak answers 201 with a Location header rather than a body, and the
	// admin client here does not surface headers. Reading the account back is
	// simpler than threading them through, and confirms it exists.
	return c.resolveUserID(strings.TrimSpace(user.Username))
}

// SetTemporaryPassword replaces a user's credential with one they must change
// at their next sign-in.
//
// Temporary on purpose. An administrator resetting a password necessarily
// learns it, and a password only its owner knows is the only kind worth having:
// forcing the change bounds how long the administrator's copy is valid.
// DeleteUser removes the account from the realm. The caller is responsible for
// what the account owned: Keycloak knows nothing about projects or datasets,
// and will happily delete the only owner of half a platform.
func (c *Client) DeleteUser(identifier string) error {
	userID, err := c.resolveUserID(identifier)
	if err != nil {
		return err
	}
	c.invalidateMembership(identifier)
	return c.adminJSON(http.MethodDelete, "/users/"+url.PathEscape(userID), nil, nil)
}

func (c *Client) SetTemporaryPassword(userID, password string) error {
	return c.adminJSON(http.MethodPut,
		"users/"+url.PathEscape(strings.TrimSpace(userID))+"/reset-password",
		map[string]any{"type": "password", "value": password, "temporary": true}, nil)
}

// UpdateUserProfile corrects the fields an administrator can get wrong.
//
// Keycloak merges the representation it is sent rather than replacing it, so
// the three fields named here are the three that change and everything else
// about the account - its username, its credentials, its group and
// organization membership - is left exactly as it was.
//
// The username is deliberately not among them. Noryx identifies a person by
// their username: it is the value in access_roles, in team_members, on every
// workspace and in every audit event. Renaming it in Keycloak would not rename
// any of those, and the account would come back to a platform where it owned
// nothing and belonged nowhere, with an audit trail that no longer resolves.
// Correcting a misspelled username means creating the account again.
func (c *Client) UpdateUserProfile(identifier string, firstName, lastName, email string) error {
	userID, err := c.requireUserID(identifier)
	if err != nil {
		return err
	}
	// Sent whether or not they are empty: clearing a field somebody filled in
	// by mistake is as much a correction as changing it, and omitting an empty
	// value would make that impossible.
	payload := map[string]any{
		"firstName": strings.TrimSpace(firstName),
		"lastName":  strings.TrimSpace(lastName),
		"email":     strings.TrimSpace(email),
	}
	// The account is reached by username as well as by id, and the email is a
	// fallback identifier, so a cached membership keyed on either is stale the
	// moment this succeeds.
	c.invalidateMembership(identifier)
	return c.adminJSON(http.MethodPut, "users/"+url.PathEscape(userID), payload, nil)
}

// SetUserEnabled turns an account on or off. Disabling is preferred to
// deletion: it stops access immediately and keeps the audit trail attributable.
// SetUserEnabled takes an id, a username or an email, like the other
// account calls.
//
// It took an id only, and the service-account screen passed a username: so
// disabling a service account answered 404 from the directory, every time,
// and the account stayed enabled with its tokens revoked - which the screen
// reported as a failure and the operator read as an outage. The validator's
// probe found it the first night it tried to put its own account away.
func (c *Client) SetUserEnabled(identifier string, enabled bool) error {
	userID, err := c.resolveUserID(identifier)
	if err != nil {
		return err
	}
	if strings.TrimSpace(userID) == "" {
		return errors.New("account " + identifier + " does not exist")
	}
	return c.adminJSON(http.MethodPut,
		"users/"+url.PathEscape(userID),
		map[string]any{"enabled": enabled}, nil)
}

func (c *Client) ListOrganizationMembers(organizationID string) ([]User, error) {
	var users []User
	if err := c.adminJSON(http.MethodGet, "organizations/"+url.PathEscape(strings.TrimSpace(organizationID))+"/members?max=200", nil, &users); err != nil {
		return nil, err
	}
	return users, nil
}

// Organization membership takes a user id, and callers hold a username.
//
// Keycloak identifies a member by its own identifier, and every screen and
// script that reaches for one holds a username instead - so the call went out
// with a name where an id belonged and came back 404. Resolving here rather
// than at each caller: the identifier a caller happens to hold is not a
// property the membership API should be sensitive to, and DeleteUser has
// resolved it this way since it was written.
//
// A name nobody can resolve is an explicit error rather than an empty string
// sent onward. Sent onward, it becomes a 404 from Keycloak that reads as "no
// such organization", which points at the wrong object entirely.
func (c *Client) AddOrganizationMember(organizationID, userID string) error {
	resolved, err := c.requireUserID(userID)
	if err != nil {
		return err
	}
	if err := c.adminJSON(http.MethodPost, "organizations/"+url.PathEscape(strings.TrimSpace(organizationID))+"/members", resolved, nil); err != nil {
		return err
	}
	c.invalidateMembership(userID)
	c.invalidateMembership(resolved)
	return nil
}

func (c *Client) RemoveOrganizationMember(organizationID, userID string) error {
	resolved, err := c.requireUserID(userID)
	if err != nil {
		return err
	}
	if err := c.adminJSON(http.MethodDelete, "organizations/"+url.PathEscape(strings.TrimSpace(organizationID))+"/members/"+url.PathEscape(resolved), nil, nil); err != nil {
		return err
	}
	// Both spellings: the cache is keyed by whatever the caller used, and a
	// membership that stays cached after a removal is a right that survives
	// being taken away.
	c.invalidateMembership(userID)
	c.invalidateMembership(resolved)
	return nil
}

// requireUserID resolves an identifier and refuses to continue without one.
func (c *Client) requireUserID(identifier string) (string, error) {
	resolved, err := c.resolveUserID(identifier)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(resolved) == "" {
		return "", ErrNoSuchUser
	}
	return resolved, nil
}

func (c *Client) HasOrganization(identifier string) (bool, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return false, nil
	}
	c.membershipMu.Lock()
	cached, ok := c.memberships[identifier]
	c.membershipMu.Unlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cached.hasOrganization, nil
	}

	userID, err := c.resolveUserID(identifier)
	if err != nil {
		return false, err
	}
	if userID == "" {
		return false, nil
	}
	organizations, err := c.ListUserOrganizations(userID)
	if err != nil {
		return false, err
	}
	hasOrganization := len(organizations) > 0
	c.membershipMu.Lock()
	c.memberships[identifier] = cachedMembership{hasOrganization: hasOrganization, expiresAt: time.Now().Add(30 * time.Second)}
	c.memberships[userID] = cachedMembership{hasOrganization: hasOrganization, expiresAt: time.Now().Add(30 * time.Second)}
	c.membershipMu.Unlock()
	return hasOrganization, nil
}

func (c *Client) ListUserOrganizations(identifier string) ([]Organization, error) {
	userID, err := c.resolveUserID(identifier)
	if err != nil {
		return nil, err
	}
	if userID == "" {
		return []Organization{}, nil
	}
	var organizations []Organization
	if err := c.adminJSON(http.MethodGet, "organizations/members/"+url.PathEscape(userID)+"/organizations", nil, &organizations); err != nil {
		return nil, err
	}
	return organizations, nil
}

// ClientAudiences returns the audiences a client's mappers add to its tokens.
//
// The platform requires an audience and the realm has to be configured to
// issue it. Nothing connected the two, so a realm missing that mapper produced
// a platform that authenticated a user and then refused every request they
// made, with no way to see why from either side.
func (c *Client) ClientAudiences(clientID string) ([]string, error) {
	var clients []struct {
		ID string `json:"id"`
	}
	if err := c.adminJSON(http.MethodGet,
		"clients?clientId="+url.QueryEscape(strings.TrimSpace(clientID)), nil, &clients); err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return nil, fmt.Errorf("no client %q in realm %s", clientID, c.realm)
	}

	var mappers []struct {
		ProtocolMapper string            `json:"protocolMapper"`
		Config         map[string]string `json:"config"`
	}
	if err := c.adminJSON(http.MethodGet,
		"clients/"+url.PathEscape(clients[0].ID)+"/protocol-mappers/models", nil, &mappers); err != nil {
		return nil, err
	}

	audiences := []string{}
	for _, mapper := range mappers {
		if mapper.ProtocolMapper != "oidc-audience-mapper" {
			continue
		}
		// Keycloak stores the audience under one of two keys depending on
		// whether it names a client or a free-form value.
		for _, key := range []string{"included.client.audience", "included.custom.audience"} {
			if value := strings.TrimSpace(mapper.Config[key]); value != "" {
				audiences = append(audiences, value)
			}
		}
	}
	return audiences, nil
}

// GetUser reads one account in full, attributes included.
//
// Separate from ListUsers on purpose: the list asks Keycloak for a brief
// representation, which omits attributes, and widening it would make every
// screen that shows thirty people pay for a field two of them use.
func (c *Client) GetUser(identifier string) (User, bool, error) {
	userID, err := c.resolveUserID(identifier)
	if err != nil || strings.TrimSpace(userID) == "" {
		return User{}, false, err
	}
	var user User
	if err := c.adminJSON(http.MethodGet, "users/"+url.PathEscape(userID), nil, &user); err != nil {
		return User{}, false, err
	}
	return user, strings.TrimSpace(user.ID) != "", nil
}

// EnsureRealmRole creates a realm role when it is missing, and says nothing
// when it is already there.
//
// Roles are how this platform already marks a kind of account - the
// administrators are a realm role, listed in one call rather than asked
// account by account. A service account is marked the same way, for the same
// reason.
func (c *Client) EnsureRealmRole(name, description string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a role name is required")
	}
	var existing struct {
		Name string `json:"name"`
	}
	if err := c.adminJSON(http.MethodGet, "roles/"+url.PathEscape(name), nil, &existing); err == nil && existing.Name != "" {
		return nil
	}
	return c.adminJSON(http.MethodPost, "roles", map[string]any{
		"name": name, "description": strings.TrimSpace(description),
	}, nil)
}

// AddRealmRole grants a realm role to an account.
func (c *Client) AddRealmRole(identifier, role string) error {
	return c.mapRealmRole(http.MethodPost, identifier, role)
}

// RemoveRealmRole withdraws a realm role from an account. Keycloak answers
// 204 whether or not the account held it, so a caller that needs to know
// asks ListRealmRoleMembers first.
func (c *Client) RemoveRealmRole(identifier, role string) error {
	return c.mapRealmRole(http.MethodDelete, identifier, role)
}

func (c *Client) mapRealmRole(method, identifier, role string) error {
	userID, err := c.resolveUserID(identifier)
	if err != nil {
		return err
	}
	if strings.TrimSpace(userID) == "" {
		return errors.New("account " + identifier + " does not exist")
	}
	var found struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := c.adminJSON(http.MethodGet, "roles/"+url.PathEscape(strings.TrimSpace(role)), nil, &found); err != nil {
		return err
	}
	if strings.TrimSpace(found.ID) == "" {
		return errors.New("role " + role + " does not exist")
	}
	return c.adminJSON(method, "users/"+url.PathEscape(userID)+"/role-mappings/realm",
		[]map[string]any{{"id": found.ID, "name": found.Name}}, nil)
}

func (c *Client) resolveUserID(identifier string) (string, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" || looksLikeUUID(identifier) {
		return identifier, nil
	}
	users, err := c.ListUsers()
	if err != nil {
		return "", err
	}
	for _, user := range users {
		if strings.EqualFold(user.Username, identifier) || strings.EqualFold(user.Email, identifier) {
			return user.ID, nil
		}
	}
	return "", nil
}

func (c *Client) invalidateMembership(identifier string) {
	c.membershipMu.Lock()
	delete(c.memberships, strings.TrimSpace(identifier))
	c.membershipMu.Unlock()
}

func looksLikeUUID(value string) bool {
	return len(value) == 36 && strings.Count(value, "-") == 4
}

func (c *Client) adminJSON(method, path string, payload any, output any) error {
	token, err := c.adminToken()
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	endpoint := fmt.Sprintf("%s/admin/realms/%s/%s", c.baseURL, url.PathEscape(c.realm), strings.TrimPrefix(path, "/"))
	// An empty path addresses the realm itself. Left as it is the URL ends in a
	// slash, which Keycloak answers with 404 - so the realm object would be
	// unreachable through this helper for no reason anybody could see.
	endpoint = strings.TrimSuffix(endpoint, "/")
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		responseBody, _ := io.ReadAll(resp.Body)
		return &APIError{Path: path, StatusCode: resp.StatusCode, Body: string(responseBody)}
	}
	if output == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(output)
}

// APIError carries the status Keycloak answered with, so a caller can tell
// "no such organization" from "the identity provider is unreachable".
//
// It used to be a formatted string. Every failure therefore became a 502, and
// an operator who mistyped an identifier went looking for a Keycloak outage.
type APIError struct {
	Path       string
	StatusCode int
	// Body is Keycloak's own response. Useful in a log and never in an API
	// response: it is another system's internals, and the caller cannot act on
	// it.
	Body string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("keycloak admin api %s status=%d body=%s", e.Path, e.StatusCode, e.Body)
}

// IsConflict reports whether Keycloak refused because the object already
// exists - a username or email already taken, most often.
func IsConflict(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict
}

// ErrNoSuchUser is a name the directory does not know.
//
// Distinct from a 404 out of Keycloak on purpose: those are indistinguishable
// from each other once they cross a handler, and a member operation that
// reported "no such organization" sent an administrator looking at the
// organization listed in front of them.
var ErrNoSuchUser = errors.New("no such user")

// IsNoSuchUser reports whether the identifier named nobody.
func IsNoSuchUser(err error) bool { return errors.Is(err, ErrNoSuchUser) }

// FieldRefusal is a validation refusal, read back from Keycloak's answer.
//
// Keycloak's user profile checks the fields and says which one it refused and
// why: `{"field":"username","errorMessage":"error-username-invalid-character"}`.
// That is not "another system's internals" - it is the one part of its answer
// the person in front of the form can act on, and it was going to the log
// while the screen said "failed to create the account".
//
// Measured on 2026-11-11: an account named "Chuck Noryx" was refused twice
// for the space in the username, and nothing on the screen said so.
type FieldRefusal struct {
	Field string
	Code  string
}

// Refusal reads a field refusal out of an error, when there is one.
func Refusal(err error) (FieldRefusal, bool) {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return FieldRefusal{}, false
	}
	var body struct {
		Field        string `json:"field"`
		ErrorMessage string `json:"errorMessage"`
		Error        string `json:"error"`
	}
	if json.Unmarshal([]byte(apiErr.Body), &body) != nil {
		return FieldRefusal{}, false
	}
	code := strings.TrimSpace(body.ErrorMessage)
	if code == "" {
		code = strings.TrimSpace(body.Error)
	}
	if code == "" {
		return FieldRefusal{}, false
	}
	return FieldRefusal{Field: strings.TrimSpace(body.Field), Code: code}, true
}

// IsNotFound reports whether Keycloak answered 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

func (c *Client) adminToken() (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" && time.Now().Before(c.tokenExpires) {
		return c.token, nil
	}
	form := url.Values{}
	form.Set("grant_type", "password")
	form.Set("client_id", "admin-cli")
	form.Set("username", c.adminUsername)
	form.Set("password", c.adminPassword)

	tokenURL := fmt.Sprintf("%s/realms/%s/protocol/openid-connect/token", c.baseURL, url.PathEscape(c.adminRealm))
	req, err := http.NewRequest(http.MethodPost, tokenURL, bytes.NewBufferString(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("keycloak token api status=%d body=%s", resp.StatusCode, string(body))
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", err
	}
	if tokenResp.AccessToken == "" {
		return "", fmt.Errorf("missing access_token in keycloak token response")
	}
	// Garde avec une marge : un jeton utilise a la seconde ou il expire est
	// refuse par le serveur, et l'appelant ne saurait pas distinguer cela
	// d'un droit manquant. Trente secondes suffisent largement, et un jeton
	// dont Keycloak ne donne pas la duree n'est pas garde du tout.
	if tokenResp.ExpiresIn > 60 {
		c.token = tokenResp.AccessToken
		c.tokenExpires = time.Now().Add(time.Duration(tokenResp.ExpiresIn-30) * time.Second)
	} else {
		c.token, c.tokenExpires = "", time.Time{}
	}
	return tokenResp.AccessToken, nil
}
