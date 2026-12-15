package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Model is an account-visible model or a clearly labeled reference choice.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Catalog describes available choices and whether manual entry is supported.
type Catalog struct {
	Models    []Model `json:"models"`
	Partial   bool    `json:"partial,omitempty"`
	Message   string  `json:"message,omitempty"`
	Manual    bool    `json:"manual,omitempty"`
	Reference bool    `json:"reference,omitempty"`
}

type modelRecord struct {
	ID          string
	Name        string
	DisplayName string `json:"display_name"`
	Model       string
}

type catalogPage struct {
	Data     []modelRecord
	HasMore  bool   `json:"has_more"`
	LastID   string `json:"last_id"`
	Error    json.RawMessage
	Success  *bool
	BaseResp struct {
		Code int `json:"status_code"`
	} `json:"base_resp"`
	// DashScope's native catalog uses a different API and response schema.
	Output struct {
		Models   []modelRecord
		Total    int
		PageSize int `json:"page_size"`
	}
}

var (
	errModelCatalog     = errors.New("未收到有效的模型列表，请检查服务地址或稍后重试")
	errModelAuth        = errors.New("模型列表认证失败，请检查 API Key 和服务区域")
	errModelUnsupported = errors.New("当前地址不支持模型列表接口")
	errModelForbidden   = errors.New("当前密钥无权列出模型")
)

func (c Config) modelsURL() string {
	if c.Provider == "dashscope" {
		return "https://dashscope.aliyuncs.com/api/v1/models"
	}
	return strings.TrimSuffix(c.endpoint(), protocolPaths[c.Protocol]) + "/models"
}

// These examples appear only on an explicit 403 or unsupported list API,
// never on bad credentials, network errors or an empty account response.
func (c Config) manualCatalog(reason error) Catalog {
	result := Catalog{Models: []Model{}, Manual: true, Message: reason.Error() + "。可手动填写模型 ID。"}
	switch c.Provider {
	case "minimax", "minimax-intl":
		result.Models = []Model{{ID: "MiniMax-M4"}, {ID: "MiniMax-M3.1-Flash"}}
	case "deepseek":
		result.Models = []Model{{ID: "deepseek-flash"}, {ID: "deepseek-v4-pro"}}
	case "openai":
		result.Models = []Model{{ID: "gpt-5.4-mini"}}
	case "anthropic":
		result.Models = []Model{{ID: "claude-haiku-4-5"}}
	case "ark":
		result.Message = reason.Error() + "。可填写方舟模型 ID 或推理接入点 ID（ep-…）。"
	}
	if len(result.Models) > 0 {
		result.Reference = true
		result.Message = reason.Error() + "。下列模型仅供参考，未验证账号权限，也可手动填写。"
	}
	return result
}

func (c Config) readModelPage(ctx context.Context, key, address string, client *http.Client) (catalogPage, error) {
	var page catalogPage
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return page, errModelCatalog
	}
	c.authenticate(req, key)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return page, ctx.Err()
		}
		return page, errors.New("无法连接模型列表接口，请检查地址和网络")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case 401:
		return page, errModelAuth
	case 403:
		return page, errModelForbidden
	case 404, 405, 501:
		return page, errModelUnsupported
	case 429:
		return page, errors.New("获取模型列表过于频繁，请稍后重试")
	default:
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return page, errors.New("已阻止模型列表重定向，请直接填写最终地址")
		}
		return page, errModelCatalog
	}
	const limit = 2 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, &page) != nil {
		return page, errModelCatalog
	}
	if page.BaseResp.Code == 1004 {
		return page, errModelAuth
	}
	if page.BaseResp.Code != 0 || (page.Success != nil && !*page.Success) || (len(page.Error) != 0 && string(page.Error) != "null") {
		return page, errModelCatalog
	}
	if c.Provider == "dashscope" && page.Output.Models != nil {
		page.Data = page.Output.Models
	}
	if page.Data == nil {
		return page, errModelCatalog
	}
	return page, nil
}

// Model IDs are displayed and may be sent back as model names, never as
// addresses. Accept namespaced IDs (e.g. org/model) but not URLs or markup.
func safeCatalogID(id, key string) bool {
	return validModelID(id) && !strings.Contains(id, key) && !strings.Contains(id, "://") && !strings.ContainsAny(id, "<>?#\\\"")
}

// ListModels queries the selected endpoint without submitting an inference request.
func (c Config) ListModels(ctx context.Context, key string, client *http.Client) (Catalog, error) {
	var result Catalog
	c, err := normalizeRoute(c)
	if err != nil {
		return result, err
	}
	if !ValidKey(key) || strings.Contains(c.BaseURL, key) {
		return result, errors.New("请输入有效的 API Key")
	}
	// Bound the entire operation, not just the individual pages.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client = boundedClient(client)
	result.Models = []Model{}
	result.Manual = c.Provider == "ark" || c.Provider == "custom"
	seen := make(map[string]bool)
	base := c.modelsURL()
	cursor := ""
	const maxItems, maxPages = 1500, 10
	for n := 1; n <= maxPages; n++ {
		// Rebuild from the trusted base each time. Never follow a response's
		// next URL or Link header, even for a partial response.
		address := base
		if c.Provider == "dashscope" {
			address += "?page_no=" + strconv.Itoa(n) + "&page_size=100"
		} else if cursor != "" {
			address += "?after_id=" + url.QueryEscape(cursor)
		}
		page, err := c.readModelPage(ctx, key, address, client)
		if err != nil {
			if n == 1 && (errors.Is(err, errModelForbidden) || errors.Is(err, errModelUnsupported)) {
				return c.manualCatalog(err), nil
			}
			return Catalog{}, err
		}
		before := len(result.Models)
		for _, raw := range page.Data {
			id := raw.ID
			if id == "" {
				id = raw.Model
			}
			if !safeCatalogID(id, key) {
				result.Partial = true
				continue
			}
			if seen[id] {
				continue
			}
			if len(result.Models) >= maxItems {
				result.Partial = true
				break
			}
			seen[id] = true
			name := strings.TrimSpace(raw.DisplayName)
			if name == "" {
				name = strings.TrimSpace(raw.Name)
			}
			if name == id || len(name) > 256 || strings.Contains(name, key) || strings.ContainsAny(name, "<>") ||
				strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
				name = ""
			}
			result.Models = append(result.Models, Model{ID: id, Name: name})
		}
		if page.Output.Models != nil && c.Provider == "dashscope" {
			size := page.Output.PageSize
			if size <= 0 {
				size = len(page.Data)
			}
			if page.Output.Total <= n*size {
				break
			}
		} else if !page.HasMore {
			break
		} else if c.Protocol == "anthropic" && safeCatalogID(page.LastID, key) && seen[page.LastID] && cursor != page.LastID {
			cursor = page.LastID
		} else {
			result.Partial = true
			break
		}
		if n == maxPages || len(result.Models) == before || len(result.Models) >= maxItems {
			result.Partial = true
			break
		}
	}
	if len(result.Models) == 0 && result.Partial {
		return Catalog{}, errModelCatalog
	}
	switch {
	case result.Partial:
		result.Manual = true
		result.Message = "已获取部分模型，可手动填写其他模型 ID。"
	case len(result.Models) == 0:
		result.Manual = true
		result.Message = "服务没有返回可见模型。请检查授权，或手动填写已开通的模型 ID。"
	case c.Provider == "ark":
		result.Message = "列表显示基础模型版本，专属推理接入点请手动填写 ep-… ID。"
	case c.Provider == "codex":
		result.Message = "列表来自 OpenAI API，请选择支持 Responses 的模型。"
	}
	return result, nil
}
