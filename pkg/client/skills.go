package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// CreateSkill registers a namespace-scoped skill.
func (c *Client) CreateSkill(ctx context.Context, req *apiv1.CreateSkillRequest) (*apiv1.SkillResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/skills", c.endpoint)
	return doJSONRequest[apiv1.SkillResponse](ctx, c, http.MethodPost, endpoint, req, http.StatusCreated, "create skill")
}

// GetSkill retrieves a skill by name in the active namespace.
func (c *Client) GetSkill(ctx context.Context, name string) (*apiv1.SkillResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/skills/%s", c.endpoint, url.PathEscape(name))
	return getJSONResource[apiv1.SkillResponse](ctx, c, endpoint, "get skill")
}

// ListSkills retrieves all skills in the active namespace.
func (c *Client) ListSkills(ctx context.Context) (*apiv1.ListSkillsResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/skills", c.endpoint)
	return getJSONResource[apiv1.ListSkillsResponse](ctx, c, endpoint, "list skills")
}

// UpdateSkill partially updates an existing skill by name.
func (c *Client) UpdateSkill(
	ctx context.Context, name string, req *apiv1.UpdateSkillRequest,
) (*apiv1.SkillResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/skills/%s", c.endpoint, url.PathEscape(name))
	return doJSONRequest[apiv1.SkillResponse](ctx, c, http.MethodPatch, endpoint, req, http.StatusOK, "update skill")
}

// DeleteSkill deletes a skill by name in the active namespace.
func (c *Client) DeleteSkill(ctx context.Context, name string) error {
	endpoint := fmt.Sprintf("%s/api/v1/skills/%s", c.endpoint, url.PathEscape(name))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete skill failed (status %d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}
