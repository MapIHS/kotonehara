package api

import (
	"context"
	"net/http"
	neturl "net/url"
)

type FacebookResult struct {
	Thumbnail string          `json:"thumbnail"`
	Videos    []FacebookVideo `json:"videos"`
	Images    []FacebookImage `json:"images"`
	// PhotoCount is higher than len(Images) when Hararest could not read them all.
	PhotoCount int `json:"photoCount"`
}

type FacebookVideo struct {
	Quality string `json:"quality"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	FSize   string `json:"fSize"`
}

type FacebookImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (c *Client) Facebook(ctx context.Context, targetURL string) (*FacebookResult, error) {
	u, err := neturl.Parse(c.BaseURL)
	if err != nil {
		return nil, err
	}
	u.Path = "/api/facebook"

	q := u.Query()
	q.Set("url", targetURL)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, readAPIError("facebook", resp)
	}

	var out APIResponse[FacebookResult]
	if err := decodeAPIResponse(resp, &out); err != nil {
		return nil, err
	}
	return &out.Data, nil
}
