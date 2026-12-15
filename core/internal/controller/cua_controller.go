/* CuaController：电脑操作接管态查询（desktop overlay 轮询「AI 正在控制电脑」提示用）。 */
package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ezharness/core/internal/service"
)

/* CuaController 电脑操作接管态表现层。 */
type CuaController struct {
	Svc *service.CuaService
}

/*
	Active GET /api/cua/active：当前是否处于电脑接管态（{active, rootId, app, since}）。
	desktop 主进程轮询它显示/隐藏屏幕提示；Esc 退出接管在 core 侧（接管态下截获 Esc，等同 action=cancel，不取消本轮）。
*/
func (c *CuaController) Active(g *gin.Context) {
	if c.Svc == nil {
		g.JSON(http.StatusOK, gin.H{"active": false})
		return
	}
	g.JSON(http.StatusOK, c.Svc.TakeoverView())
}
