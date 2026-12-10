package agentgw

import (
	"context"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/proto"
)

// Desktop joins a browser to a server's remote desktop until either side ends
// it. The VNC traffic has its own connection to the agent, like a file does.
func (g *Gateway) Desktop(name string, browser *websocket.Conn) error {
	a, err := g.featureAgent(name, proto.FeatureDesktop)
	if err != nil {
		return err
	}
	c, err := g.open(context.Background(), a, proto.FSReq{Op: proto.FSDesktopOpen})
	if err != nil {
		return err
	}
	defer c.cleanup()
	defer c.end(true)
	agent, err := agentUpgrader.Upgrade(c.w, c.r, nil)
	if err != nil {
		return errLost
	}
	defer agent.Close()

	done := make(chan struct{}, 2)
	go func() { relay(agent, browser); done <- struct{}{} }()
	go func() { relay(browser, agent); done <- struct{}{} }()
	ping := time.NewTicker(proto.PingEvery)
	defer ping.Stop()
	for {
		select {
		case <-done:
			return nil
		case <-ping.C:
			soon := time.Now().Add(10 * time.Second)
			if agent.WriteControl(websocket.PingMessage, nil, soon) != nil || browser.WriteControl(websocket.PingMessage, nil, soon) != nil {
				return nil
			}
		}
	}
}

func relay(dst, src *websocket.Conn) {
	src.SetReadLimit(1 << 20)
	src.SetPongHandler(func(string) error { return src.SetReadDeadline(time.Now().Add(proto.DeadAfter)) })
	for {
		src.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		_, b, err := src.ReadMessage()
		if err != nil {
			return
		}
		dst.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if dst.WriteMessage(websocket.BinaryMessage, b) != nil {
			return
		}
	}
}
