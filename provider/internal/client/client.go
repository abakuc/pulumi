// Package client consumes the public capability contract. It has no access to
// platform storage, runners, identity issuance or internal execution mechanisms.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Origin = "https://abakuc.com"

var organisationPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
var idPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var revisionPattern = regexp.MustCompile(`^(?:[1-9][0-9]{0,8}|1000000000)$`)

func ValidOrganisation(s string) bool { return organisationPattern.MatchString(s) }
func ValidID(s string) bool           { return idPattern.MatchString(s) }

type Project struct {
	ID                 string `json:"id"`
	OrganisationID     string `json:"organisationId"`
	Name               string `json:"name"`
	DeletionProtection bool   `json:"deletionProtection"`
	ResourceVersion    string `json:"resourceVersion"`
	Phase              string `json:"phase"`
}
type Resolution struct {
	OrganisationID string   `json:"organisationId"`
	State          string   `json:"state"`
	ID             string   `json:"id,omitempty"`
	Resource       *Project `json:"resource,omitempty"`
}

// Error deliberately excludes remote diagnostic text and credentials.
type Error struct {
	Status   int
	NotFound bool
}

func (e *Error) Error() string { return fmt.Sprintf("Abakuc request refused (HTTP %d)", e.Status) }
func Missing(err error) bool   { var e *Error; return errors.As(err, &e) && e.NotFound }

type Client struct {
	organisation, token, origin string
	http                        *http.Client
}

func New(organisation, token, origin string, allowLoopback bool) (*Client, error) {
	if !ValidOrganisation(organisation) || token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid organisation or missing access token")
	}
	if origin == "" {
		origin = Origin
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("invalid API origin")
	}
	local := allowLoopback && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "[::1]" || u.Hostname() == "::1")
	if origin != Origin && !local {
		return nil, errors.New("untrusted API origin")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{organisation: organisation, token: token, origin: origin, http: &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) invoke(ctx context.Context, operation string, input map[string]any, output any) error {
	input["organisationId"] = c.organisation
	data, err := json.Marshal(input)
	if err != nil {
		return errors.New("invalid request")
	}
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/capabilities/project_config."+operation+"/invoke", bytes.NewReader(data))
		if err != nil {
			return errors.New("invalid request")
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("Abakuc transport failed; mutation outcome may be unknown")
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 65537))
		resp.Body.Close()
		if readErr != nil || len(body) > 65536 {
			return errors.New("invalid Abakuc response; mutation outcome may be unknown")
		}
		if resp.StatusCode == http.StatusOK {
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) != nil || fields == nil {
				return errors.New("invalid Abakuc response")
			}
			required := []string{"organisationId"}
			switch operation {
			case "get", "create", "update":
				required = append(required, "id", "name", "deletionProtection", "resourceVersion", "phase")
			case "delete":
				required = append(required, "id", "deleted", "resourceVersion")
			case "resolve_create":
				required = append(required, "state")
			}
			for _, field := range required {
				if value, ok := fields[field]; !ok || string(value) == "null" {
					return errors.New("incomplete Abakuc response")
				}
			}
			var state string
			_ = json.Unmarshal(fields["state"], &state)
			if operation == "resolve_create" && state == "ready" {
				var resource map[string]json.RawMessage
				if json.Unmarshal(fields["resource"], &resource) != nil || resource == nil {
					return errors.New("invalid resolved Project response")
				}
				for _, field := range []string{"id", "organisationId", "name", "deletionProtection", "resourceVersion", "phase"} {
					if value, ok := resource[field]; !ok || string(value) == "null" {
						return errors.New("incomplete resolved Project response")
					}
				}
			}
			if json.Unmarshal(body, output) != nil {
				return errors.New("invalid Abakuc response")
			}
			return nil
		}
		if attempt < 2 && (resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504) {
			delay := time.Duration(attempt+1) * 100 * time.Millisecond
			if retry := resp.Header.Get("Retry-After"); retry != "" {
				if seconds, e := strconv.ParseUint(retry, 10, 32); e == nil {
					if seconds > 30 {
						return &Error{Status: resp.StatusCode}
					}
					delay = time.Duration(seconds) * time.Second
				} else if deadline, e := http.ParseTime(retry); e == nil {
					delay = time.Until(deadline)
					if delay > 30*time.Second {
						return &Error{Status: resp.StatusCode}
					}
					if delay < 0 {
						delay = 0
					}
				}
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &failure)
		return &Error{Status: resp.StatusCode, NotFound: operation == "get" && resp.StatusCode == 404 && failure.Error == "not_found"}
	}
	return errors.New("Abakuc retry budget exhausted")
}

func (c *Client) validProject(p Project, expectedID string) bool {
	return p.OrganisationID == c.organisation && ValidID(p.ID) && (expectedID == "" || p.ID == expectedID) && revisionPattern.MatchString(p.ResourceVersion) && p.Phase == "Ready" && p.Name != ""
}
func (c *Client) project(ctx context.Context, op string, in map[string]any, expectedID string) (Project, error) {
	var p Project
	err := c.invoke(ctx, op, in, &p)
	if err == nil && !c.validProject(p, expectedID) {
		err = errors.New("invalid Project response")
	}
	return p, err
}
func (c *Client) Get(ctx context.Context, id string) (Project, error) {
	if !ValidID(id) {
		return Project{}, errors.New("invalid Project ID")
	}
	return c.project(ctx, "get", map[string]any{"id": id}, id)
}
func (c *Client) Create(ctx context.Context, name string, protect bool, key string) (Project, error) {
	return c.project(ctx, "create", map[string]any{"name": name, "deletionProtection": protect, "idempotencyKey": key}, "")
}
func (c *Client) Update(ctx context.Context, id, revision, name string, protect bool, key string) (Project, error) {
	return c.project(ctx, "update", map[string]any{"id": id, "name": name, "deletionProtection": protect, "expectedRevision": revision, "idempotencyKey": key}, id)
}
func (c *Client) Delete(ctx context.Context, id, revision, key string) error {
	var result struct {
		ID             string `json:"id"`
		OrganisationID string `json:"organisationId"`
		Deleted        bool   `json:"deleted"`
		Revision       string `json:"resourceVersion"`
	}
	err := c.invoke(ctx, "delete", map[string]any{"id": id, "expectedRevision": revision, "idempotencyKey": key}, &result)
	if err == nil && (result.ID != id || result.OrganisationID != c.organisation || !result.Deleted || !revisionPattern.MatchString(result.Revision)) {
		return errors.New("invalid deletion response")
	}
	return err
}
func (c *Client) Resolve(ctx context.Context, key string) (Resolution, error) {
	var r Resolution
	err := c.invoke(ctx, "resolve_create", map[string]any{"idempotencyKey": key}, &r)
	if err != nil {
		return Resolution{}, err
	}
	valid := r.OrganisationID == c.organisation
	switch r.State {
	case "absent":
		valid = valid && r.ID == "" && r.Resource == nil
	case "ready":
		valid = valid && r.ID == "" && r.Resource != nil
		if r.Resource != nil {
			valid = valid && c.validProject(*r.Resource, "")
		}
	case "deleted":
		valid = valid && ValidID(r.ID) && r.Resource == nil
	default:
		valid = false
	}
	if !valid {
		return Resolution{}, errors.New("invalid create resolution")
	}
	return r, nil
}
