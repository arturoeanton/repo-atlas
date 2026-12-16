package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/acme/orders/internal/domain"
	"github.com/acme/orders/internal/ports"
)

type StripeGateway struct {
	apiKey string
	client *http.Client
}

var _ ports.PaymentGateway = (*StripeGateway)(nil)

func NewStripeGateway(apiKey string) *StripeGateway {
	return &StripeGateway{apiKey: apiKey, client: http.DefaultClient}
}

// Ping checks connectivity at startup (outgoing HTTP client call).
func (g *StripeGateway) Ping() error {
	resp, err := http.Get("https://api.stripe.com/v1/balance")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

func (g *StripeGateway) Charge(ctx context.Context, o *domain.Order) (string, error) {
	form := url.Values{
		"amount":             {strconv.FormatInt(o.AmountCents, 10)},
		"currency":           {o.Currency},
		"metadata[order_id]": {o.ID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.stripe.com/v1/charges", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(g.apiKey, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := g.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("stripe: status %d", resp.StatusCode)
	}
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, json.NewDecoder(resp.Body).Decode(&out)
}
