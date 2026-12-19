package dream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	Model    = "deepseek/deepseek-v4.1-flash-1214"
	Provider = "deepinfra/fp8"
	endpoint = "https://openrouter.ai/api/v1/chat/completions"
)

var (
	ErrPolicy   = errors.New("dream policy blocked request")
	ErrBudget   = errors.New("dream spending cap reached")
	ErrProvider = errors.New("dream provider unavailable")
	ErrBilling  = errors.New("dream cost could not be verified")
)

// Reserve charges the worst-case cost durably BEFORE sending. The returned
// function releases only the unused portion after verified billing. A crash,
// timeout or invalid receipt leaves the whole reservation charged.
type Reserve func(ctx context.Context, micros int64) (func(actual int64) error, error)

type Router struct {
	Key     string
	Reserve Reserve
	client  *http.Client
}

func NewRouter(key string, reserve Reserve) *Router {
	return &Router{Key: key, Reserve: reserve, client: &http.Client{
		Timeout:       180 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (r *Router) For(ctx context.Context) Complete {
	return func(prompt string, data any, name string, format obj, limit int) (json.RawMessage, int64, error) {
		if r.Reserve == nil || r.Key == "" || limit <= 0 || limit > 8000 {
			return nil, 0, ErrPolicy
		}
		evidence, err := json.Marshal(data)
		if err != nil {
			return nil, 0, ErrPolicy
		}
		const inputPrice, outputPrice = 0.12, 0.36 // USD per million tokens
		payload, err := json.Marshal(obj{
			"model": Model, "max_tokens": limit, "temperature": 0, "reasoning": obj{"effort": "none"},
			"provider": obj{"only": []string{Provider}, "allow_fallbacks": false, "require_parameters": true,
				"data_collection": "deny", "zdr": true, "max_price": obj{"prompt": inputPrice, "completion": outputPrice, "request": 0}},
			"messages":        []obj{{"role": "system", "content": prompt}, {"role": "user", "content": string(evidence)}},
			"response_format": obj{"type": "json_schema", "json_schema": obj{"name": name, "strict": true, "schema": format}},
		})
		if err != nil || len(payload) > 200000 {
			return nil, 0, ErrPolicy
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, 0, ErrProvider
		}
		req.Header.Set("Authorization", "Bearer "+r.Key)
		req.Header.Set("Content-Type", "application/json")
		// One token per UTF-8 byte of the complete wire request plus envelope
		// overhead, and the full output allowance including reasoning.
		bound := int64(math.Ceil(inputPrice*float64(len(payload)+4096) + outputPrice*float64(limit)))
		settle, err := r.Reserve(ctx, bound)
		if err != nil {
			return nil, 0, err
		}
		resp, err := r.client.Do(req)
		if err != nil {
			return nil, bound, ErrProvider
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, bound, ErrProvider
		}
		var out struct {
			Model, Provider string
			Choices         []struct {
				Finish  string `json:"finish_reason"`
				Message struct{ Content string }
			}
			Usage struct{ Cost *float64 }
		}
		d := json.NewDecoder(io.LimitReader(resp.Body, 2<<20))
		if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || out.Usage.Cost == nil || *out.Usage.Cost < 0 || *out.Usage.Cost > float64(bound)/1e6 {
			return nil, bound, ErrBilling
		}
		cost := int64(math.Ceil(*out.Usage.Cost * 1e6))
		if settle(cost) != nil {
			return nil, bound, ErrBilling
		}
		if !strings.EqualFold(out.Provider, "DeepInfra") || out.Model != Model {
			return nil, cost, ErrPolicy
		}
		if len(out.Choices) != 1 || out.Choices[0].Finish != "stop" || !json.Valid([]byte(out.Choices[0].Message.Content)) {
			return nil, cost, ErrResponse
		}
		return json.RawMessage(out.Choices[0].Message.Content), cost, nil
	}
}
