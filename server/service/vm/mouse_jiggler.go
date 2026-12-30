package vm

import (
	"NanoKVM-Server/proto"
	"NanoKVM-Server/service/vm/jiggler"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

func (s *Service) GetMouseJiggler(c *gin.Context) {
	var rsp proto.Response

	rsp.OkRspWithData(c, jiggler.GetJiggler().Status())
}

func (s *Service) SetMouseJiggler(c *gin.Context) {
	var req proto.SetMouseJigglerReq
	var rsp proto.Response

	err := proto.ParseFormRequest(c, &req)
	if err != nil {
		rsp.ErrRsp(c, -1, "invalid arguments")
		return
	}

	// Older dashboards send whole hours.
	if req.MaxHours != nil {
		seconds := int64(*req.MaxHours) * 3600
		req.MaxSeconds = &seconds
	}
	var state jiggler.Status
	if req.StartMs != nil {
		state, err = jiggler.GetJiggler().Start(*req.StartMs)
	} else {
		state, err = jiggler.GetJiggler().Configure(req.Enabled, req.Mode, req.MaxSeconds)
	}
	if err != nil {
		if err == jiggler.ErrNoMouseEndpoint {
			rsp.ErrRsp(c, -3, err.Error())
			return
		}
		log.Warnf("set mouse jiggler: %v", err)
		rsp.ErrRsp(c, -2, "operation failed")
		return
	}
	rsp.OkRspWithData(c, state)
}
