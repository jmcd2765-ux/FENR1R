// Package ai asks the owner's language model for a reply.
package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Message is one line of conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request is what Fenr1r wants answered.
type Request struct {
	System      string
	Messages    []Message
	Temperature float64
	MaxTokens   int
}

// Model says which model to use and where it runs.
type Model struct {
	Kind string `json:"kind"` // ollama, or openai for every server that copies its API
	URL  string `json:"url"`
	Name string `json:"name"`
	Key  string `json:"-"`
}

var client = &http.Client{Transport: &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	MaxIdleConnsPerHost: 4, IdleConnTimeout: 10 * time.Minute, TLSHandshakeTimeout: 8 * time.Second,
}}

func (m Model) call(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	base := strings.TrimRight(m.URL, "/")
	req, err := http.NewRequestWithContext(ctx, method, base+path, r)
	if err != nil {
		return nil, errors.New("the AI's address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	if m.Key != "" && m.Kind != "ollama" {
		req.Header.Set("Authorization", "Bearer "+m.Key)
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		host := base
		if u, e := url.Parse(base); e == nil {
			host = u.Host
		}
		return nil, fmt.Errorf("no AI is answering at %s", host)
	}
	if res.StatusCode/100 != 2 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return nil, fmt.Errorf("the AI said %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	return res, nil
}

// Models lists the models the server offers.
func (m Model) Models(ctx context.Context) ([]string, error) {
	path := "/models"
	if m.Kind == "ollama" {
		path = "/api/tags"
	}
	res, err := m.call(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var v struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v); err != nil {
		return nil, errors.New("that address does not list any models")
	}
	out := []string{}
	for _, x := range v.Models {
		out = append(out, x.Name)
	}
	for _, x := range v.Data {
		out = append(out, x.ID)
	}
	return out, nil
}

// Stream asks for a reply and calls on for every piece of it.
func (m Model) Stream(ctx context.Context, r Request, on func(string)) error {
	if m.Name == "" {
		return errors.New("choose a model first")
	}
	body := map[string]any{"model": m.Name, "stream": true, "messages": append([]Message{{"system", r.System}}, r.Messages...)}
	path := "/chat/completions"
	if m.Kind == "ollama" {
		path = "/api/chat"
		body["keep_alive"] = "30m"
		body["think"] = false // hidden reasoning is too slow for a game
		body["options"] = map[string]any{"temperature": r.Temperature, "num_predict": r.MaxTokens}
	} else {
		body["temperature"], body["max_tokens"] = r.Temperature, r.MaxTokens
	}
	res, err := m.call(ctx, "POST", path, body)
	// Some models refuse a setting. Learn it from the answer and leave it out.
	for _, k := range []string{"think", "temperature", "max_tokens"} {
		if err == nil || !strings.Contains(err.Error(), "said 400") || !strings.Contains(err.Error(), k) || body[k] == nil {
			continue
		}
		delete(body, k)
		if k == "max_tokens" {
			body["max_completion_tokens"] = max(1200, r.MaxTokens*4)
		}
		res, err = m.call(ctx, "POST", path, body)
	}
	if err != nil {
		return err
	}
	defer res.Body.Close()
	lines := bufio.NewReader(res.Body)
	for {
		l, err := lines.ReadBytes('\n')
		l = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(l), []byte("data:")))
		if string(l) == "[DONE]" {
			return nil
		}
		var ev struct {
			Message Message `json:"message"`
			Choices []struct {
				Delta Message `json:"delta"`
			} `json:"choices"`
			Done  bool            `json:"done"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(l, &ev) == nil {
			if len(ev.Error) > 0 && string(ev.Error) != "null" {
				return fmt.Errorf("the AI stopped: %s", ev.Error)
			}
			t := ev.Message.Content
			if len(ev.Choices) > 0 {
				t = ev.Choices[0].Delta.Content
			}
			if t != "" {
				on(t)
			}
			if ev.Done {
				return nil
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
