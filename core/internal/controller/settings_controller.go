/* SettingsController：设置与长期记忆。 */
package controller

import (
	"encoding/base64"
	"errors"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/service"
)

/* SettingsController 设置表现层。 */
type SettingsController struct {
	Settings *service.SettingsService
	Memory   *service.MemoryService
}

/* GetSettings GET /api/settings。 */
func (c *SettingsController) GetSettings(g *gin.Context) {
	g.JSON(http.StatusOK, c.Settings.Get())
}

/* UpdateSettings POST /api/settings。 */
func (c *SettingsController) UpdateSettings(g *gin.Context) {
	var st service.SettingsView
	if err := g.ShouldBindJSON(&st); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := c.Settings.Update(g.Request.Context(), st); err != nil {
		/* 运行中拒绝改配置是 409，其余（取值校验等）按无效输入 400 */
		if errors.Is(err, domain.ErrBusy) {
			g.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* GetCapabilities GET /api/capabilities（能力开关定义与当前状态）。 */
func (c *SettingsController) GetCapabilities(g *gin.Context) {
	g.JSON(http.StatusOK, gin.H{"items": c.Settings.Capabilities()})
}

/* ToggleCapability POST /api/capabilities/:id/enabled（开关能力并重建 agent）。 */
func (c *SettingsController) ToggleCapability(g *gin.Context) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := c.Settings.ToggleCapability(g.Request.Context(), g.Param("id"), body.Enabled); err != nil {
		if errors.Is(err, domain.ErrBusy) {
			g.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* GetModels GET /api/models。 */
func (c *SettingsController) GetModels(g *gin.Context) {
	g.JSON(http.StatusOK, c.Settings.GetModels())
}

/* UpdateModels POST /api/models（每槽至多一条启用，保存后重建 agent）。 */
func (c *SettingsController) UpdateModels(g *gin.Context) {
	var m domain.ModelsConfig
	if err := g.ShouldBindJSON(&m); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := c.Settings.UpdateModels(g.Request.Context(), m); err != nil {
		g.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
GetSecurity GET /api/security：配置项与配置值分开给。

	items  配置项定义（全集 + 默认值），来自代码——前端据此渲染，不自己维护清单
	values 用户改过的值（key → {level, list}），没改过的项不在里面

一项的生效值 = values[key] ?? items 里那一项的默认。
*/
func (c *SettingsController) GetSecurity(g *gin.Context) {
	g.JSON(http.StatusOK, c.Settings.SecurityRules())
}

/* UpdateSecurity POST /api/security：只提交值 {"values": {key: {level, list}}}。 */
func (c *SettingsController) UpdateSecurity(g *gin.Context) {
	var body struct {
		Values map[string]domain.ToolRuleValue `json:"values"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	skipped, err := c.Settings.UpdateSecurity(g.Request.Context(), body.Values)
	if err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	/* skipped 非空说明前端提交了已不存在的项（旧页面/旧缓存）：保存照旧成功，
	   把跳过的键交给前端提示——既不卡整单，也不静默丢 */
	g.JSON(http.StatusOK, gin.H{"ok": true, "skipped": skipped})
}

/* GetMemoryConfig GET /api/memory/config（记忆页技能清单与会话目录）。 */
func (c *SettingsController) GetMemoryConfig(g *gin.Context) {
	g.JSON(http.StatusOK, c.Memory.Config(g.Request.Context()))
}

/* GetLongterm GET /api/memory/longterm（条目式长期记忆全量）。 */
func (c *SettingsController) GetLongterm(g *gin.Context) {
	v, err := c.Memory.Longterm(g.Request.Context())
	if err != nil {
		g.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, v)
}

/*
SaveLongtermItems POST /api/memory/longterm/:target（user|soul 整组保存）。

	只收 id/text：id 空为新增（服务端补号），updatedAt 由服务端盖章。
*/
func (c *SettingsController) SaveLongtermItems(g *gin.Context) {
	var body struct {
		Items []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"items"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	items := make([]hooks.MemoryItem, 0, len(body.Items))
	for _, it := range body.Items {
		items = append(items, hooks.MemoryItem{ID: it.ID, Text: it.Text})
	}
	if err := c.Memory.SaveLongtermItems(g.Request.Context(), g.Param("target"), items); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true, "items": items})
}

/* GetProject GET /api/memory/project/:id（项目记忆详情）。 */
func (c *SettingsController) GetProject(g *gin.Context) {
	v, err := c.Memory.GetProject(g.Request.Context(), g.Param("id"))
	if err != nil {
		g.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, v)
}

/* SaveProject POST /api/memory/project（新建/更新项目记忆）。 */
func (c *SettingsController) SaveProject(g *gin.Context) {
	var body struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	id, err := c.Memory.SaveProject(g.Request.Context(), body.ID, body.Name, body.Description, body.Content)
	if err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true, "id": id})
}

/* DeleteProject DELETE /api/memory/project/:id。 */
func (c *SettingsController) DeleteProject(g *gin.Context) {
	if err := c.Memory.DeleteProject(g.Request.Context(), g.Param("id")); err != nil {
		if os.IsNotExist(err) {
			g.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* DecideMemoryPending POST /api/memory/pending/:id/decide，body {accept}（确认应用/取消丢弃）。 */
func (c *SettingsController) DecideMemoryPending(g *gin.Context) {
	var body struct {
		Accept bool `json:"accept"`
	}
	_ = g.ShouldBindJSON(&body) // 空体按取消处理
	result, err := c.Memory.DecideMemoryPending(g.Request.Context(), g.Param("id"), body.Accept)
	if err != nil {
		if os.IsNotExist(err) {
			g.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true, "result": result})
}

/* CreateSkill POST /api/memory/skills（zip base64 新建技能，名称自动推导）。 */
func (c *SettingsController) CreateSkill(g *gin.Context) {
	var body struct {
		Data string `json:"data"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": "data 不是有效的 base64"})
		return
	}
	if err := c.Memory.CreateSkill(g.Request.Context(), data); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* GetSkill GET /api/memory/skills/:id（清单字段 + SKILL.md 正文）。 */
func (c *SettingsController) GetSkill(g *gin.Context) {
	v, err := c.Memory.SkillContent(g.Request.Context(), g.Param("id"))
	if err != nil {
		g.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, v)
}

/* DeleteSkill DELETE /api/memory/skills/:id。 */
func (c *SettingsController) DeleteSkill(g *gin.Context) {
	if err := c.Memory.DeleteSkill(g.Request.Context(), g.Param("id")); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* ToggleSkill POST /api/memory/skills/:id/enabled（启停技能）。 */
func (c *SettingsController) ToggleSkill(g *gin.Context) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := c.Memory.ToggleSkill(g.Request.Context(), g.Param("id"), body.Enabled); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
CallModel POST /api/open/model/call：直调大模型（OpenAPI 面，与 /api/open/mcp/call 同级
系统内置能力）。body {model?, prompt, images?: [路径]}；返回 {result}。
*/
func (c *SettingsController) CallModel(g *gin.Context) {
	var req struct {
		Model  string   `json:"model"`
		Prompt string   `json:"prompt"`
		Images []string `json:"images"`
	}
	if err := g.ShouldBindJSON(&req); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result, err := c.Settings.ModelCall(g.Request.Context(), req.Model, req.Prompt, req.Images)
	if err != nil {
		g.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"result": result})
}
