package gotify

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

// SendMessage sends a message. It uses the app token; with only a client
// token or Basic auth, set msg.AppID (Gotify 3+).
func (c *Client) SendMessage(ctx context.Context, msg MessageParams) (*Message, error) {
	if msg.Message == "" {
		return nil, errors.New("gotify: message is required")
	}
	if c.appToken == "" && msg.AppID == 0 {
		return nil, errors.New("gotify: sending without an AppToken needs AppID")
	}
	if msg.AppID < 0 {
		return nil, errors.New("gotify: invalid AppID")
	}
	var out Message
	if err := c.do(ctx, "POST", "/message", nil, msg, &out, AuthApp); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListMessagesOptions selects a page of messages.
type ListMessagesOptions struct {
	// AppID limits the list to one application.
	AppID int64
	// Limit is 1 to 200; 0 uses the server default (100).
	Limit int
	// Since returns only messages with an ID below this; 0 starts at the newest.
	Since int64
}

// Messages returns one page of messages, newest first.
func (c *Client) Messages(ctx context.Context, opts ListMessagesOptions) (*PagedMessages, error) {
	path := "/message"
	if opts.AppID != 0 {
		p, err := idPath("/application/%s/message", opts.AppID)
		if err != nil {
			return nil, err
		}
		path = p
	}
	if opts.Since < 0 {
		return nil, errors.New("gotify: Since must not be negative")
	}
	if opts.Limit < 0 || opts.Limit > 200 {
		return nil, errors.New("gotify: Limit must be 0 to 200")
	}
	q := url.Values{}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Since > 0 {
		q.Set("since", strconv.FormatInt(opts.Since, 10))
	}
	var page PagedMessages
	if err := c.do(ctx, "GET", path, q, nil, &page, AuthClient); err != nil {
		return nil, err
	}
	if page.Messages == nil {
		page.Messages = []Message{}
	}
	return &page, nil
}

// EachMessageOptions configures EachMessage.
type EachMessageOptions struct {
	// AppID limits the walk to one application.
	AppID int64
	// PageSize is messages per request, 1 to 200. 0 means 100.
	PageSize int
}

// ErrPagingStuck is returned by EachMessage when the server's paging doesn't move forward.
var ErrPagingStuck = errors.New("gotify: paging did not move forward")

// EachMessage calls fn for every message, newest first, fetching pages as it
// goes. Return false from fn to stop. It pages with paging.since, so it works
// with Gotify 3's relative paging.next, Gotify 2's absolute one, and behind a
// proxy that serves Gotify under a subpath.
func (c *Client) EachMessage(ctx context.Context, opts EachMessageOptions, fn func(Message) bool) error {
	limit := opts.PageSize
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 200 {
		return errors.New("gotify: PageSize must be 1 to 200")
	}
	var since int64
	for {
		page, err := c.Messages(ctx, ListMessagesOptions{AppID: opts.AppID, Limit: limit, Since: since})
		if err != nil {
			return err
		}
		for _, m := range page.Messages {
			if !fn(m) {
				return nil
			}
		}
		next := page.Paging.Since
		if page.Paging.Next == "" || next <= 0 || len(page.Messages) == 0 {
			return nil
		}
		if since != 0 && next >= since {
			return ErrPagingStuck
		}
		since = next
	}
}

// DeleteMessage deletes one message.
func (c *Client) DeleteMessage(ctx context.Context, id int64) error {
	p, err := idPath("/message/%s", id)
	if err != nil {
		return err
	}
	return c.do(ctx, "DELETE", p, nil, nil, nil, AuthClient)
}

// DeleteAllMessages deletes every message of the user.
func (c *Client) DeleteAllMessages(ctx context.Context) error {
	return c.do(ctx, "DELETE", "/message", nil, nil, nil, AuthClient)
}

// DeleteAppMessages deletes every message of one application.
func (c *Client) DeleteAppMessages(ctx context.Context, appID int64) error {
	p, err := idPath("/application/%s/message", appID)
	if err != nil {
		return err
	}
	return c.do(ctx, "DELETE", p, nil, nil, nil, AuthClient)
}

// newerThan returns messages with an ID above lastID, oldest first. When
// there are more than limit, it keeps the newest limit.
func (c *Client) newerThan(ctx context.Context, lastID int64, limit int) ([]Message, error) {
	var out []Message
	err := c.EachMessage(ctx, EachMessageOptions{PageSize: 200}, func(m Message) bool {
		if m.ID <= lastID || len(out) >= limit {
			return false
		}
		out = append(out, m)
		return true
	})
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, err
}
