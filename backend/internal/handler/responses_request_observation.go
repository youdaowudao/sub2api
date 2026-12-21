package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"github.com/gin-gonic/gin"
	"time"
)

func startResponsesObservation(c *gin.Context, o *requestobservation.Observation, at time.Time) {
	id, _ := c.Request.Context().Value(ctxkey.RequestID).(string)
	o.Update(func(v *requestobservation.Snapshot) { v.ReceivedAt = &at; v.GatewayRequestID = id })
}
