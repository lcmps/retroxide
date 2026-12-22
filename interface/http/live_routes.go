package http

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/auth"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/live"
)

// liveHeartbeat keeps proxies from closing a quiet stream, and is how often the stream's token
// is checked again: a stream ends once its token expires or its session is signed out. Tests
// shorten it.
var liveHeartbeat = 25 * time.Second

const (
	// liveGap is the least time between two notices, so a busy moment sends a few, not hundreds.
	liveGap = 250 * time.Millisecond
	// maxLiveTopics bounds the topics one stream watches.
	maxLiveTopics = 64
)

// liveNotice is the data of a "change" event: the topics that changed since the last one.
type liveNotice struct {
	Topics []string `json:"topics"`
}

type liveHandler struct {
	hub           *live.Hub
	authenticator Authenticator
}

// registerLiveRoutes mounts the event stream that tells pages what changed.
func registerLiveRoutes(api *gin.RouterGroup, hub *live.Hub, authenticator Authenticator) {
	handler := liveHandler{hub: hub, authenticator: authenticator}
	api.GET("/events", requireService(hub != nil), handler.stream)
}

// stream sends a "ready" event, then a "change" event naming the topics that changed, for the
// topics listed in ?topics= (comma-separated). It is a Server-Sent Events stream.
func (handler liveHandler) stream(c *gin.Context) {
	requester := requesterFromContext(c)
	var topics []string
	for topic := range strings.SplitSeq(c.Query("topics"), ",") {
		if topic = strings.TrimSpace(topic); topic == "" {
			continue
		}
		adminOnly, ok := live.ParseTopic(topic)
		if !ok {
			writeError(c, fault.Validation("unknown topic: "+topic))
			return
		}
		if adminOnly && !requester.IsAdmin() {
			writeError(c, fault.Forbidden())
			return
		}
		topics = append(topics, topic)
	}
	if len(topics) == 0 || len(topics) > maxLiveTopics {
		writeError(c, fault.Validation("topics must list between 1 and 64 topics"))
		return
	}
	token, _ := auth.ExtractBearerToken(c.GetHeader("Authorization"))

	sub := handler.hub.Subscribe(topics)
	defer handler.hub.Unsubscribe(sub)
	// A stream stays open far longer than the server's write deadline allows other responses.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	header := c.Writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	if !handler.send(c, "event: ready\ndata: {}\n\n") {
		return
	}

	ctx := c.Request.Context()
	heartbeat := time.NewTicker(liveHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.Done():
			return
		case <-heartbeat.C:
			if _, err := handler.authenticator.Authenticate(ctx, token); err != nil {
				return
			}
			if !handler.send(c, ": ping\n\n") {
				return
			}
		case <-sub.Changed():
			data, err := json.Marshal(liveNotice{Topics: sub.Take()})
			if err != nil || !handler.send(c, "event: change\ndata: "+string(data)+"\n\n") {
				return
			}
			select {
			case <-time.After(liveGap):
			case <-ctx.Done():
				return
			case <-sub.Done():
				return
			}
		}
	}
}

func (handler liveHandler) send(c *gin.Context, event string) bool {
	if _, err := c.Writer.WriteString(event); err != nil {
		return false
	}
	c.Writer.Flush()
	return true
}
