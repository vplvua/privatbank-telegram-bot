// Package privatbank is a minimal client for the PrivatBank Autoclient statements API.
// See docs/privatbank-api-reference.md.
package privatbank

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// DefaultBaseURL is the production PrivatBank Autoclient API.
const DefaultBaseURL = "https://acp.privatbank.ua"

const (
	userAgent = "privatbank-tg-bot"
	pageLimit = "100"
	// maxPages guards against an endless followId loop.
	maxPages = 100
)

// Transaction is one statement row. Only the fields the bot uses are decoded.
type Transaction struct {
	TRANTYPE               string `json:"TRANTYPE"` // C = credit, D = debit
	SUM                    string `json:"SUM"`
	CCY                    string `json:"CCY"`
	OSND                   string `json:"OSND"`
	AUT_CNTR_NAM           string `json:"AUT_CNTR_NAM"`
	DATE_TIME_DAT_OD_TIM_P string `json:"DATE_TIME_DAT_OD_TIM_P"`
	REF                    string `json:"REF"`
	REFN                   string `json:"REFN"`
	PR_PR                  string `json:"PR_PR"`
	FL_REAL                string `json:"FL_REAL"`
}

// TxnKey is the official unique transaction key: REF + REFN.
func TxnKey(t Transaction) string { return t.REF + t.REFN }

// IsConfirmed reports whether the transaction is real and posted.
func IsConfirmed(t Transaction) bool { return t.PR_PR == "r" && t.FL_REAL == "r" }

// Client talks to the PrivatBank API for a single account.
type Client struct {
	BaseURL string
	Token   string
	Account string
	HTTP    *http.Client
}

// New returns a client with a 30s HTTP timeout.
func New(token, account string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		Token:   token,
		Account: account,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

type settingsResponse struct {
	Status   string `json:"status"`
	Settings struct {
		Phase       string `json:"phase"`
		WorkBalance string `json:"work_balance"`
	} `json:"settings"`
}

type transactionsResponse struct {
	Status        string        `json:"status"`
	ExistNextPage bool          `json:"exist_next_page"`
	NextPageID    *string       `json:"next_page_id"`
	Transactions  []Transaction `json:"transactions"`
}

// Ready checks /api/statements/settings. ok=false with a reason means the
// server is not in working state and this pass should be skipped. A non-nil
// error means the request itself failed (network, HTTP status, bad JSON).
func (c *Client) Ready(ctx context.Context) (ok bool, reason string, err error) {
	var data settingsResponse
	if err := c.get(ctx, "/api/statements/settings", nil, &data); err != nil {
		return false, "", fmt.Errorf("privatbank settings: %w", err)
	}
	switch {
	case data.Status != "SUCCESS":
		return false, "API status: " + data.Status, nil
	case data.Settings.Phase != "WRK":
		return false, "server phase: " + data.Settings.Phase, nil
	case data.Settings.WorkBalance == "Y":
		return false, "work_balance is Y, requests not allowed", nil
	}
	return true, "", nil
}

// Interim fetches all pages of the interim (current operating day) statement
// and returns only confirmed transactions.
func (c *Client) Interim(ctx context.Context) ([]Transaction, error) {
	var out []Transaction
	followID := ""
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("privatbank interim: more than %d pages, aborting", maxPages)
		}
		q := url.Values{}
		q.Set("acc", c.Account)
		q.Set("limit", pageLimit)
		if followID != "" {
			q.Set("followId", followID)
		}

		var data transactionsResponse
		if err := c.get(ctx, "/api/statements/transactions/interim", q, &data); err != nil {
			return nil, fmt.Errorf("privatbank interim: %w", err)
		}
		if data.Status != "SUCCESS" {
			return nil, fmt.Errorf("privatbank interim: API status %s", data.Status)
		}
		for _, t := range data.Transactions {
			if IsConfirmed(t) {
				out = append(out, t)
			}
		}

		if !data.ExistNextPage || data.NextPageID == nil || *data.NextPageID == "" {
			return out, nil
		}
		followID = *data.NextPageID
	}
}

func (c *Client) get(ctx context.Context, path string, q url.Values, dst any) error {
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("token", c.Token)
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	req.Header.Set("User-Agent", userAgent)

	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(dst); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}
