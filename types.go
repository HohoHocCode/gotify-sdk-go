package gotify

import "time"

// Extras namespaces known to Gotify clients.
const (
	ExtrasDisplay       = "client::display"
	ExtrasNotification  = "client::notification"
	ExtrasAction        = "client::action"
	ExtrasAndroidAction = "android::action"
)

// Extras holds message extras keyed by "namespace::key". The values of the known
// namespaces can be the typed structs below or plain maps.
type Extras map[string]any

// DisplayExtras is client::display: how clients render the message.
type DisplayExtras struct {
	// "text/plain" or "text/markdown".
	ContentType string `json:"contentType,omitempty"`
}

// NotificationExtras is client::notification.
type NotificationExtras struct {
	Click       *ClickAction `json:"click,omitempty"`
	BigImageURL string       `json:"bigImageUrl,omitempty"`
}

// ClickAction is the URL opened when the notification is clicked.
type ClickAction struct {
	URL string `json:"url"`
}

// ActionExtras is client::action: buttons that send an HTTP request (web UI
// 3.2.0+). The web UI sends the request from the browser, so the target needs CORS.
type ActionExtras struct {
	Buttons []ActionButton `json:"buttons"`
}

// ActionButton is one button under client::action.
type ActionButton struct {
	Label string     `json:"label"`
	HTTP  HTTPAction `json:"http"`
}

// HTTPAction is the request an ActionButton sends.
type HTTPAction struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// AndroidActionExtras is android::action.
type AndroidActionExtras struct {
	OnReceive *IntentAction `json:"onReceive,omitempty"`
}

// IntentAction is the intent the Android app opens when the message arrives.
type IntentAction struct {
	IntentURL string `json:"intentUrl"`
}

// Message is a message as Gotify returns it.
type Message struct {
	ID int64 `json:"id"`
	// AppID is the application that sent it.
	AppID   int64  `json:"appid"`
	Message string `json:"message"`
	// Title is the application name when the sender left it empty.
	Title    string    `json:"title"`
	Priority int       `json:"priority"`
	Extras   Extras    `json:"extras,omitempty"`
	Date     time.Time `json:"date"`
}

// MessageParams is a message to send.
type MessageParams struct {
	Message string `json:"message"`
	Title   string `json:"title,omitempty"`
	// Priority defaults to the application's default priority when nil.
	Priority *int   `json:"priority,omitempty"`
	Extras   Extras `json:"extras,omitempty"`
	// AppID posts as this application. Needed when sending with a client token
	// or Basic auth (Gotify 3+); the server ignores it with an app token.
	AppID int64 `json:"appid,omitempty"`
}

// Priority returns a pointer to p, for MessageParams.Priority.
func Priority(p int) *int { return &p }

// Paging is the paging block of a message list.
type Paging struct {
	// Next is the path of the next page: relative on Gotify 3, an absolute URL
	// on Gotify 2. Empty on the last page. EachMessage doesn't use it.
	Next string `json:"next,omitempty"`
	Size int    `json:"size"`
	// Since is what to pass as since for the next page. 0 on the last page.
	Since int64 `json:"since"`
	Limit int   `json:"limit"`
}

// PagedMessages is one page of messages, newest first.
type PagedMessages struct {
	Paging   Paging    `json:"paging"`
	Messages []Message `json:"messages"`
}

// Application is a message source.
type Application struct {
	ID int64 `json:"id"`
	// Token is only set by CreateApplication. Gotify 3 doesn't return tokens
	// from list or update calls; use RotateApplicationToken for a new one.
	Token       string `json:"token,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Internal is true for apps that belong to plugins. They can't be deleted.
	Internal bool `json:"internal"`
	// Image is a path relative to the server, e.g. "image/abc.png". See ImageURL.
	Image           string     `json:"image"`
	DefaultPriority int        `json:"defaultPriority"`
	CreatedAt       *time.Time `json:"createdAt,omitempty"` // Gotify 3+
	LastUsed        *time.Time `json:"lastUsed,omitempty"`  // Gotify 2.4+, nil when never used
	SortKey         string     `json:"sortKey,omitempty"`   // Gotify 3+: order in the web UI
}

// ApplicationParams creates or updates an application. Gotify replaces all
// fields on update, so a zero Description or DefaultPriority resets it.
type ApplicationParams struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	DefaultPriority int    `json:"defaultPriority"`
	SortKey         string `json:"sortKey,omitempty"` // Gotify 3+
}

// ClientInfo is a client (a token that reads messages and manages the account).
type ClientInfo struct {
	ID int64 `json:"id"`
	// Token is only set by CreateClient.
	Token     string     `json:"token,omitempty"`
	Name      string     `json:"name"`
	CreatedAt *time.Time `json:"createdAt,omitempty"` // Gotify 3+
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
	// ElevatedUntil is set while the client is elevated (Gotify 3+).
	ElevatedUntil *time.Time `json:"elevatedUntil,omitempty"`
	// ExpiresAfterInactivitySeconds is 0 when the client never expires (Gotify 3+).
	ExpiresAfterInactivitySeconds int64      `json:"expiresAfterInactivitySeconds,omitempty"`
	ExpiresAt                     *time.Time `json:"expiresAt,omitempty"`
}

// ClientParams creates or updates a client.
type ClientParams struct {
	Name string `json:"name"`
	// ExpiresAfterInactivitySeconds deletes the client after this many seconds
	// without use; 0 means never. On create nil means never; on update nil keeps
	// the current value (Gotify 3+).
	ExpiresAfterInactivitySeconds *int64 `json:"expiresAfterInactivitySeconds,omitempty"`
}

// Seconds returns a pointer to s, for ClientParams.ExpiresAfterInactivitySeconds.
func Seconds(s int64) *int64 { return &s }

// User is a Gotify user.
type User struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Admin     bool       `json:"admin"`
	CreatedAt *time.Time `json:"createdAt,omitempty"` // Gotify 3+
}

// CurrentUser is the user behind the credentials in use.
type CurrentUser struct {
	User
	// ClientID is the client behind the token in use, 0 with Basic auth (Gotify 3+).
	ClientID int64 `json:"clientId,omitempty"`
	// ElevatedUntil is set while that client is elevated (Gotify 3+).
	ElevatedUntil *time.Time `json:"elevatedUntil,omitempty"`
}

// CreateUserParams creates a user.
type CreateUserParams struct {
	Name  string `json:"name"`
	Pass  string `json:"pass"`
	Admin bool   `json:"admin"`
}

// UpdateUserParams updates a user. Admin is replaced, so false makes the user a
// non-admin. Leave Pass empty to keep the current password.
type UpdateUserParams struct {
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	Pass  string `json:"pass,omitempty"`
}

// Plugin is an installed server plugin.
type Plugin struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Token        string     `json:"token"`
	ModulePath   string     `json:"modulePath"`
	Author       string     `json:"author,omitempty"`
	Website      string     `json:"website,omitempty"`
	License      string     `json:"license,omitempty"`
	Enabled      bool       `json:"enabled"`
	Capabilities []string   `json:"capabilities"`
	CreatedAt    *time.Time `json:"createdAt,omitempty"`
}

// Health is the server health: "green", "orange" or "red" for each part.
type Health struct {
	Health   string `json:"health"`
	Database string `json:"database"`
}

// VersionInfo is the server version.
type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
}

// ServerInfo is GET /gotifyinfo (Gotify 3+): which features the server has on.
type ServerInfo struct {
	Version          string `json:"version"`
	Register         bool   `json:"register"`
	LocalAuth        bool   `json:"localAuth"`
	OIDC             bool   `json:"oidc"`
	OIDCIdpName      string `json:"oidcIdpName"`
	OIDCAutoRedirect bool   `json:"oidcAutoRedirect"`
}
