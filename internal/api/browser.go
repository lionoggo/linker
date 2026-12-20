package api

// OpenBrowserRequest is the desktop-only POST /v1/app/open-url contract.
type OpenBrowserRequest struct {
	URL string `json:"url"`
}

type OpenBrowserResult struct {
	Opened bool `json:"opened"`
}
