package controller

import (
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"

	"github.com/gin-gonic/gin"
)

type TestConfigController struct {
	clientService  service.ClientService
	inboundService service.InboundService
	xrayService    service.XrayService
}

func NewTestConfigController(g *gin.RouterGroup) *TestConfigController {
	a := &TestConfigController{}
	g.POST("/create", a.create)
	g.GET("/clients", a.listClients)
	g.GET("/batches", a.listBatches)
	g.GET("/batch/:batchId", a.getBatch)
	g.POST("/delete/:batchId", a.deleteBatch)
	return a
}

func (a *TestConfigController) listClients(c *gin.Context) {
	result, err := a.clientService.ListTestConfigs()
	jsonObj(c, result, err)
}

func (a *TestConfigController) listBatches(c *gin.Context) {
	result, err := a.clientService.ListTestConfigBatches()
	jsonObj(c, result, err)
}

func (a *TestConfigController) getBatch(c *gin.Context) {
	result, err := a.clientService.GetTestConfigBatch(&a.inboundService, c.Param("batchId"), resolveHost(c))
	jsonObj(c, result, err)
}

func (a *TestConfigController) create(c *gin.Context) {
	var req service.TestConfigCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	result, needRestart, err := a.clientService.CreateTestConfigs(&a.inboundService, req, resolveHost(c))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}

func (a *TestConfigController) deleteBatch(c *gin.Context) {
	result, needRestart, err := a.clientService.DeleteTestConfigBatch(&a.inboundService, c.Param("batchId"))
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	notifyClientsChanged()
}
