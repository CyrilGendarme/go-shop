// Package aliexpress is a small client of the AliExpress Open Platform (IOP gateway,
// api-sg.aliexpress.com) for dropshipping: it places orders at AliExpress for the
// lines of a paid shop order (aliexpress.ds.order.create), reads their status and
// tracking numbers (aliexpress.ds.trade.order.get) and reads products to map shop
// variants to AliExpress SKUs (aliexpress.ds.product.get).
//
// Setup: create an app of type "Dropshipping" at https://openservice.aliexpress.com,
// set its callback URL to https://<site>/api/shop/admin/aliexpress/callback, put
// ALIEXPRESS_APP_KEY / ALIEXPRESS_APP_SECRET in the environment, then press
// "Connect AliExpress" in the admin panel (OAuth). Tokens are refreshed by the server.
package aliexpress

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
)

// DefaultBaseURL is the IOP gateway.
const DefaultBaseURL = "https://api-sg.aliexpress.com"

// Token is the OAuth session of the AliExpress buyer account.
type Token struct {
	AccessToken      string    `json:"access_token"`
	RefreshToken     string    `json:"refresh_token"`
	ExpiresAt        time.Time `json:"expires_at"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	Account          string    `json:"account,omitempty"`
	UserID           string    `json:"user_id,omitempty"`
	Updated          time.Time `json:"updated"`
}

// Client calls the IOP gateway. Tokens are kept in TokenFile.
type Client struct {
	AppKey, AppSecret string
	BaseURL           string
	HTTPClient        *http.Client
	tokens            *jsonfile.File[Token]
	Now               func() time.Time
}

// New returns a client keeping its OAuth token at tokenPath.
func New(appKey, appSecret, tokenPath string) *Client {
	return &Client{AppKey: appKey, AppSecret: appSecret, BaseURL: DefaultBaseURL, tokens: jsonfile.New[Token](tokenPath),
		HTTPClient: &http.Client{Timeout: 30 * time.Second}, Now: time.Now}
}

// FromEnv reads ALIEXPRESS_APP_KEY, ALIEXPRESS_APP_SECRET (and ALIEXPRESS_BASE_URL);
// nil when the key is not set.
func FromEnv(tokenPath string) *Client {
	k, s := os.Getenv("ALIEXPRESS_APP_KEY"), os.Getenv("ALIEXPRESS_APP_SECRET")
	if k == "" || s == "" {
		return nil
	}
	c := New(k, s, tokenPath)
	if u := os.Getenv("ALIEXPRESS_BASE_URL"); u != "" {
		c.BaseURL = strings.TrimRight(u, "/")
	}
	if t := os.Getenv("ALIEXPRESS_ACCESS_TOKEN"); t != "" {
		_, _ = c.tokens.Update(func(tok *Token) error {
			if tok.AccessToken == "" {
				*tok = Token{AccessToken: t, ExpiresAt: time.Now().Add(365 * 24 * time.Hour), Updated: time.Now().UTC()}
			}
			return nil
		})
	}
	return c
}

// Sign computes the IOP signature: HMAC-SHA256 of apiPath (only for /rest system
// calls such as "/auth/token/create") followed by the sorted parameters as
// key1value1key2value2…, upper-case hex.
func Sign(secret, apiPath string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "sign" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(apiPath)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(params[k])
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(b.String()))
	return strings.ToUpper(hex.EncodeToString(m.Sum(nil)))
}

// Error is an error answer of the gateway.
type Error struct {
	Code, Message, RequestID string
}

func (e *Error) Error() string {
	return fmt.Sprintf("aliexpress: %s %s (request %s)", e.Code, e.Message, e.RequestID)
}

// ErrNotConnected means no OAuth token: connect the account in the admin panel.
var ErrNotConnected = errors.New("aliexpress: account not connected (admin → Suppliers → Connect AliExpress)")

func (c *Client) post(ctx context.Context, endpoint string, params map[string]string) (map[string]json.RawMessage, error) {
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("aliexpress: HTTP %d: %.200s", resp.StatusCode, b)
	}
	if raw, ok := out["error_response"]; ok {
		var e struct {
			Code      any    `json:"code"`
			Msg       string `json:"msg"`
			SubMsg    string `json:"sub_msg"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		}
		_ = json.Unmarshal(raw, &e)
		return nil, &Error{Code: fmt.Sprint(e.Code), Message: strings.TrimSpace(e.Msg + " " + e.SubMsg + " " + e.Message), RequestID: e.RequestID}
	}
	if raw, ok := out["code"]; ok {
		var code string
		if json.Unmarshal(raw, &code) != nil {
			code = string(raw)
		}
		if code != "0" && code != "" {
			var msg, rid string
			_ = json.Unmarshal(out["message"], &msg)
			_ = json.Unmarshal(out["request_id"], &rid)
			return nil, &Error{Code: code, Message: msg, RequestID: rid}
		}
	}
	return out, nil
}

func (c *Client) sys(method string) map[string]string {
	p := map[string]string{
		"app_key":     c.AppKey,
		"timestamp":   strconv.FormatInt(c.Now().UnixMilli(), 10),
		"sign_method": "sha256",
		"partner_id":  "go-shop",
	}
	if method != "" {
		p["method"] = method
		p["format"] = "json"
		p["v"] = "2.0"
	}
	return p
}

// AuthorizeURL is where the shop owner signs in to AliExpress to connect the app.
func (c *Client) AuthorizeURL(redirectURI, state string) string {
	q := url.Values{"response_type": {"code"}, "force_auth": {"true"}, "redirect_uri": {redirectURI}, "client_id": {c.AppKey}, "state": {state}}
	return c.BaseURL + "/oauth/authorize?" + q.Encode()
}

type tokenResp struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpireTime       int64  `json:"expire_time"`              // ms since epoch
	RefreshValidTime int64  `json:"refresh_token_valid_time"` // ms since epoch
	ExpiresIn        int64  `json:"expires_in"`               // seconds
	Account          string `json:"account"`
	UserID           string `json:"user_id"`
	SellerID         string `json:"seller_id"`
}

func (c *Client) token(ctx context.Context, apiPath string, extra map[string]string) (Token, error) {
	p := c.sys("")
	for k, v := range extra {
		p[k] = v
	}
	p["sign"] = Sign(c.AppSecret, apiPath, p)
	out, err := c.post(ctx, "/rest"+apiPath, p)
	if err != nil {
		return Token{}, err
	}
	b, _ := json.Marshal(out)
	var r tokenResp
	if err := json.Unmarshal(b, &r); err != nil || r.AccessToken == "" {
		return Token{}, fmt.Errorf("aliexpress: no token in the answer")
	}
	now := c.Now().UTC()
	t := Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken, Account: r.Account, UserID: r.UserID, Updated: now}
	switch {
	case r.ExpireTime > 0:
		t.ExpiresAt = time.UnixMilli(r.ExpireTime).UTC()
	case r.ExpiresIn > 0:
		t.ExpiresAt = now.Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	if r.RefreshValidTime > 0 {
		t.RefreshExpiresAt = time.UnixMilli(r.RefreshValidTime).UTC()
	}
	_, err = c.tokens.Update(func(old *Token) error { *old = t; return nil })
	return t, err
}

// Exchange turns the OAuth code of the callback into a token (and stores it).
func (c *Client) Exchange(ctx context.Context, code string) (Token, error) {
	return c.token(ctx, "/auth/token/create", map[string]string{"code": code})
}

// Refresh renews the access token with the refresh token.
func (c *Client) Refresh(ctx context.Context) (Token, error) {
	t, _ := c.tokens.Read()
	if t.RefreshToken == "" {
		return Token{}, ErrNotConnected
	}
	return c.token(ctx, "/auth/token/refresh", map[string]string{"refresh_token": t.RefreshToken})
}

// Token returns the stored token (refreshed when it expires within a day).
func (c *Client) Token(ctx context.Context) (Token, error) {
	t, err := c.tokens.Read()
	if err != nil {
		return t, err
	}
	if t.AccessToken == "" {
		return t, ErrNotConnected
	}
	if !t.ExpiresAt.IsZero() && c.Now().Add(24*time.Hour).After(t.ExpiresAt) && t.RefreshToken != "" {
		if nt, err := c.Refresh(ctx); err == nil {
			return nt, nil
		} else if c.Now().After(t.ExpiresAt) {
			return t, err
		}
	}
	return t, nil
}

// Status of the connection, for the admin panel.
func (c *Client) Status() Token {
	t, _ := c.tokens.Read()
	t.AccessToken, t.RefreshToken = mask(t.AccessToken), mask(t.RefreshToken)
	return t
}

// Disconnect forgets the token.
func (c *Client) Disconnect() error {
	_, err := c.tokens.Update(func(t *Token) error { *t = Token{}; return nil })
	return err
}

func mask(s string) string {
	if len(s) < 8 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}

// Call runs a business API method with the buyer's session and returns the body
// of "<method with _>_response" (or the whole answer).
func (c *Client) Call(ctx context.Context, method string, params map[string]string) (json.RawMessage, error) {
	t, err := c.Token(ctx)
	if err != nil {
		return nil, err
	}
	p := c.sys(method)
	p["session"] = t.AccessToken
	for k, v := range params {
		p[k] = v
	}
	p["sign"] = Sign(c.AppSecret, "", p)
	out, err := c.post(ctx, "/sync", p)
	if err != nil {
		return nil, err
	}
	if raw, ok := out[strings.ReplaceAll(method, ".", "_")+"_response"]; ok {
		return raw, nil
	}
	b, _ := json.Marshal(out)
	return b, nil
}

// Address is the delivery address sent to AliExpress.
type Address struct {
	FullName      string `json:"full_name"`
	ContactPerson string `json:"contact_person,omitempty"`
	Address       string `json:"address"`
	Address2      string `json:"address2,omitempty"`
	City          string `json:"city"`
	Province      string `json:"province"`
	Zip           string `json:"zip"`
	Country       string `json:"country"` // ISO 3166-1 alpha-2
	MobileNo      string `json:"mobile_no"`
	PhoneCountry  string `json:"phone_country"` // calling code, e.g. "+32"
	Locale        string `json:"locale,omitempty"`
	VATNo         string `json:"vat_no,omitempty"`
}

// Item is one product of an AliExpress order.
type Item struct {
	ProductID            string `json:"product_id"`
	ProductCount         int64  `json:"product_count"`
	SKUAttr              string `json:"sku_attr,omitempty"` // e.g. "14:193#Black;5:100014064"
	LogisticsServiceName string `json:"logistics_service_name,omitempty"`
	OrderMemo            string `json:"order_memo,omitempty"`
}

// PlaceOrder is the request of PlaceOrder.
type PlaceOrder struct {
	OutOrderID string  `json:"out_order_id,omitempty"`
	Address    Address `json:"logistics_address"`
	Items      []Item  `json:"product_items"`
	// PayCurrency and TryToPay: pay right away with the account's saved method.
	PayCurrency string `json:"-"`
	TryToPay    bool   `json:"-"`
}

// PlaceOrder creates AliExpress orders (one per seller) and returns their ids.
func (c *Client) PlaceOrder(ctx context.Context, po PlaceOrder) ([]string, error) {
	dto, _ := json.Marshal(po)
	params := map[string]string{"param_place_order_request4_open_api_d_t_o": string(dto)}
	if po.PayCurrency != "" || po.TryToPay {
		ext, _ := json.Marshal(map[string]any{"payment": map[string]string{"pay_currency": po.PayCurrency, "try_to_pay": strconv.FormatBool(po.TryToPay)}})
		params["ds_extend_request"] = string(ext)
	}
	raw, err := c.Call(ctx, "aliexpress.ds.order.create", params)
	if err != nil {
		return nil, err
	}
	var r struct {
		Result struct {
			IsSuccess bool            `json:"is_success"`
			ErrorCode string          `json:"error_code"`
			ErrorMsg  string          `json:"error_msg"`
			OrderList json.RawMessage `json:"order_list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("aliexpress: order answer: %w", err)
	}
	ids := idList(r.Result.OrderList)
	if !r.Result.IsSuccess || len(ids) == 0 {
		msg := strings.TrimSpace(r.Result.ErrorCode + " " + r.Result.ErrorMsg)
		if msg == "" {
			msg = fmt.Sprintf("%.300s", raw)
		}
		return nil, &Error{Code: r.Result.ErrorCode, Message: msg}
	}
	return ids, nil
}

// idList reads [1,2], ["1"], {"number":[1]} …
func idList(raw json.RawMessage) []string {
	var out []string
	var anyv any
	if json.Unmarshal(raw, &anyv) != nil {
		return nil
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case float64:
			out = append(out, strconv.FormatFloat(x, 'f', 0, 64))
		case string:
			if x != "" {
				out = append(out, x)
			}
		}
	}
	walk(anyv)
	return out
}

// OrderInfo is the status of an AliExpress order.
type OrderInfo struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"`           // PLACE_ORDER_SUCCESS, WAIT_SELLER_SEND_GOODS, WAIT_BUYER_ACCEPT_GOODS, FINISH, IN_CANCEL…
	LogisticsStatus string     `json:"logistics_status"` // NO_LOGISTICS, SELLER_SEND_GOODS, BUYER_ACCEPT_GOODS…
	AmountCents     int64      `json:"amount_cents"`
	Currency        string     `json:"currency"`
	Tracking        []Tracking `json:"tracking,omitempty"`
}

// Tracking is a parcel of an AliExpress order.
type Tracking struct {
	Number  string `json:"number"`
	Service string `json:"service"`
}

// Shipped reports whether the seller sent the goods.
func (o OrderInfo) Shipped() bool {
	return len(o.Tracking) > 0 || o.Status == "WAIT_BUYER_ACCEPT_GOODS" || o.Status == "SELLER_PART_SEND_GOODS" || o.LogisticsStatus == "SELLER_SEND_GOODS"
}

// Finished reports whether the order is complete (delivered and confirmed).
func (o OrderInfo) Finished() bool {
	return o.Status == "FINISH" || o.LogisticsStatus == "BUYER_ACCEPT_GOODS"
}

// Canceled reports whether AliExpress closed the order without delivering.
func (o OrderInfo) Canceled() bool { return o.Status == "IN_CANCEL" }

// GetOrder reads an AliExpress order.
func (c *Client) GetOrder(ctx context.Context, id string) (OrderInfo, error) {
	q, _ := json.Marshal(map[string]string{"order_id": id})
	raw, err := c.Call(ctx, "aliexpress.ds.trade.order.get", map[string]string{"single_order_query": string(q)})
	if err != nil {
		return OrderInfo{}, err
	}
	var r struct {
		Result struct {
			OrderStatus     string `json:"order_status"`
			LogisticsStatus string `json:"logistics_status"`
			OrderAmount     struct {
				Amount       any    `json:"amount"`
				CurrencyCode string `json:"currency_code"`
			} `json:"order_amount"`
			LogisticsInfoList json.RawMessage `json:"logistics_info_list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return OrderInfo{}, fmt.Errorf("aliexpress: order %s: %w", id, err)
	}
	info := OrderInfo{ID: id, Status: r.Result.OrderStatus, LogisticsStatus: r.Result.LogisticsStatus, Currency: r.Result.OrderAmount.CurrencyCode}
	if f, err := strconv.ParseFloat(fmt.Sprint(r.Result.OrderAmount.Amount), 64); err == nil {
		info.AmountCents = int64(f*100 + 0.5)
	}
	info.Tracking = trackingList(r.Result.LogisticsInfoList)
	return info, nil
}

func trackingList(raw json.RawMessage) []Tracking {
	var out []Tracking
	var anyv any
	if json.Unmarshal(raw, &anyv) != nil {
		return nil
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			if no, ok := x["logistics_no"].(string); ok && no != "" {
				svc, _ := x["logistics_service"].(string)
				out = append(out, Tracking{Number: no, Service: svc})
				return
			}
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(anyv)
	return out
}

// SKU is a purchasable variant of an AliExpress product.
type SKU struct {
	ID         string            `json:"id"`
	Attr       string            `json:"sku_attr"`
	Properties map[string]string `json:"properties"` // e.g. Color → Black
	PriceCents int64             `json:"price_cents"`
	Currency   string            `json:"currency"`
	Stock      int64             `json:"stock"`
}

// Product is the subset of aliexpress.ds.product.get the admin panel shows.
type Product struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Image    string   `json:"image,omitempty"`
	SKUs     []SKU    `json:"skus"`
	Shipping []string `json:"shipping,omitempty"` // logistics service names, when returned
}

// GetProduct reads an AliExpress product and its SKUs.
func (c *Client) GetProduct(ctx context.Context, productID, shipTo, currency, lang string) (Product, error) {
	raw, err := c.Call(ctx, "aliexpress.ds.product.get", map[string]string{"product_id": productID, "ship_to_country": shipTo,
		"target_currency": currency, "target_language": strings.ToUpper(lang)})
	if err != nil {
		return Product{}, err
	}
	var r struct {
		Result struct {
			Base struct {
				Subject string `json:"subject"`
			} `json:"ae_item_base_info_dto"`
			Media struct {
				Images string `json:"image_urls"`
			} `json:"ae_multimedia_info_dto"`
			SKUs struct {
				List []struct {
					ID         any    `json:"id"`
					SKUID      any    `json:"sku_id"`
					Attr       string `json:"sku_attr"`
					Price      string `json:"sku_price"`
					OfferPrice string `json:"offer_sale_price"`
					Currency   string `json:"currency_code"`
					Stock      any    `json:"sku_available_stock"`
					Props      struct {
						List []struct {
							Name  string `json:"sku_property_name"`
							Value string `json:"sku_property_value"`
							Def   string `json:"property_value_definition_name"`
						} `json:"ae_sku_property_d_t_o"`
					} `json:"ae_sku_property_dtos"`
				} `json:"ae_item_sku_info_d_t_o"`
			} `json:"ae_item_sku_info_dtos"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Product{}, fmt.Errorf("aliexpress: product %s: %w", productID, err)
	}
	p := Product{ID: productID, Title: r.Result.Base.Subject}
	if imgs := strings.Split(r.Result.Media.Images, ";"); len(imgs) > 0 {
		p.Image = imgs[0]
	}
	for _, s := range r.Result.SKUs.List {
		sku := SKU{Attr: s.Attr, Currency: s.Currency, Properties: map[string]string{}}
		sku.ID = fmt.Sprint(firstNonNil(s.SKUID, s.ID))
		price := s.OfferPrice
		if price == "" {
			price = s.Price
		}
		if f, err := strconv.ParseFloat(price, 64); err == nil {
			sku.PriceCents = int64(f*100 + 0.5)
		}
		if f, err := strconv.ParseFloat(fmt.Sprint(s.Stock), 64); err == nil {
			sku.Stock = int64(f)
		}
		for _, pr := range s.Props.List {
			v := pr.Def
			if v == "" {
				v = pr.Value
			}
			sku.Properties[pr.Name] = v
		}
		p.SKUs = append(p.SKUs, sku)
	}
	return p, nil
}

func firstNonNil(v ...any) any {
	for _, x := range v {
		if x != nil {
			return x
		}
	}
	return ""
}

// CallingCode returns the international calling code of a country ("BE" → "+32").
func CallingCode(country string) string {
	return callingCodes[strings.ToUpper(country)]
}

var callingCodes = map[string]string{
	"AT": "+43", "BE": "+32", "BG": "+359", "CH": "+41", "CY": "+357", "CZ": "+420", "DE": "+49", "DK": "+45", "EE": "+372",
	"ES": "+34", "FI": "+358", "FR": "+33", "GB": "+44", "GR": "+30", "HR": "+385", "HU": "+36", "IE": "+353", "IS": "+354",
	"IT": "+39", "LI": "+423", "LT": "+370", "LU": "+352", "LV": "+371", "MC": "+377", "MT": "+356", "NL": "+31", "NO": "+47",
	"PL": "+48", "PT": "+351", "RO": "+40", "SE": "+46", "SI": "+386", "SK": "+421", "US": "+1", "CA": "+1", "AU": "+61",
	"NZ": "+64", "JP": "+81", "KR": "+82", "BR": "+55", "MX": "+52", "IL": "+972", "TR": "+90", "UA": "+380", "AD": "+376",
}

// SplitPhone returns the calling code and the national number of phone for country.
func SplitPhone(phone, country string) (code, number string) {
	p := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r == '+' {
			return r
		}
		return -1
	}, phone)
	cc := CallingCode(country)
	if strings.HasPrefix(p, "00") {
		p = "+" + p[2:]
	}
	if strings.HasPrefix(p, "+") {
		if cc != "" && strings.HasPrefix(p, cc) {
			return cc, strings.TrimPrefix(p, cc)
		}
		for l := 4; l >= 2; l-- {
			if len(p) > l {
				for _, v := range callingCodes {
					if v == p[:l] {
						return v, p[l:]
					}
				}
			}
		}
		return "", strings.TrimPrefix(p, "+")
	}
	return cc, strings.TrimPrefix(p, "0")
}
