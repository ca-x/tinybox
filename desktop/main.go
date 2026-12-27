package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/ca-x/tinybox/internal/client"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	uiterminal "github.com/nsgo-dev/nsgo/ui/terminal"
)

func main() { nsgo.Run(Root, nsgo.WindowSize(980, 680)) }

type connection struct {
	name string
	conn *client.Remote
}

func Root(cx *core.Scope) core.Node {
	ctx, cancel := context.WithCancel(context.Background())
	cx.Cleanup(cancel)
	colors := ui.ColorsOf(cx)
	addr := core.NewSignal(cx, "http://127.0.0.1:8080")
	key := core.NewSignal(cx, "")
	message := core.NewSignal(cx, "连接 TinyBox 服务。密钥仅保留在本次应用进程中。")
	boxes := core.NewSignalFunc(cx, []client.Box(nil), slices.Equal[[]client.Box])
	busy := core.NewSignal(cx, false)
	current := core.NewSignal(cx, (*connection)(nil))
	var connected client.Server
	load := func() {
		if busy.Get() {
			return
		}
		s, err := client.New(addr.Get(), key.Get())
		if err != nil {
			message.Set(err.Error())
			return
		}
		busy.Set(true)
		message.Set("正在获取实例…")
		boxes.Set(nil)
		go func() {
			list, err := s.List(ctx)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					message.Set(err.Error())
					return
				}
				connected = s
				message.Set(fmt.Sprintf("%d 个实例 · 选择一个实例进入交互终端", len(list)))
				boxes.Set(list)
			})
		}()
	}
	open := func(b client.Box) {
		if busy.Get() {
			return
		}
		busy.Set(true)
		message.Set("正在连接 " + b.Name + "…")
		s := connected
		go func() {
			conn, err := s.Connect(ctx, b)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					message.Set(err.Error())
					return
				}
				current.Set(&connection{b.Name, conn})
			})
		}()
	}
	reset := func() { boxes.Set(nil); connected = client.Server{}; message.Set("重新加载实例后连接。") }
	body := core.Dynamic(func(cx *core.Scope) core.Node {
		if c := current.Get(); c != nil {
			state := core.NewSignal(cx, "已连接")
			t, err := terminal.New(terminal.Options{Conn: c.conn, ImageLimit: -1, OnExit: func(int) { cx.Post(func() { state.Set("会话结束") }) }})
			if err != nil {
				c.conn.Close()
				cx.Post(func() { current.Set(nil); message.Set(err.Error()) })
				return core.Group{}
			}
			cx.Cleanup(func() { t.Close() })
			bar := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16}, Children: []core.Node{
				ui.Text("TinyBox  /  "+c.name, 16, ui.Medium, colors.Text),
				core.Text{ContentFunc: state.Get, Style: core.Style{FlexGrow: 1}, StyleFunc: ui.Colored(colors.Muted)},
				ui.Button{Text: "断开并返回", Variant: ui.ButtonSecondary, OnPress: func() { current.Set(nil); load() }},
			}}
			theme, _ := terminal.GhosttyTheme("GitHub Dark")
			return core.View{Style: core.Style{FlexGrow: 1, Gap: 12}, Children: []core.Node{bar, uiterminal.View{Terminal: t, Label: "远程终端", AutoFocus: true, Theme: theme, DarkTheme: theme, Padding: terminal.Padding{X: 12, Y: 10}, Style: core.Style{FlexGrow: 1}}}}
		}
		list := core.Dynamic(func(cx *core.Scope) core.Node {
			var rows []core.Node
			for _, b := range boxes.Get() {
				status, action := "已停止", "启动并连接"
				if b.Running {
					status, action = "运行中", "连接终端"
				}
				rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16, Padding: core.Symmetric(8, 0)}, Children: []core.Node{
					core.Text{Content: b.Name, Style: core.Style{FlexGrow: 1, FontSize: 15}, StyleFunc: ui.Colored(colors.Text)},
					ui.Text(fmt.Sprintf("%s   ·   %s %s   ·   %d MiB", status, b.Image, b.Architecture, b.Memory), 13, ui.Regular, colors.Muted), ui.Button{TestID: "connect-" + b.ID, Text: action, Disabled: busy.Get, OnPress: func() { open(b) }},
				}})
			}
			return core.Scroll{Style: core.Style{FlexGrow: 1}, Children: rows}
		})
		return core.View{Style: core.Style{FlexGrow: 1, Padding: core.All(20), Gap: 14}, Children: []core.Node{
			ui.Text("TinyBox", 26, ui.Medium, colors.Text),
			ui.Text("服务器地址", 14, ui.Regular, colors.Text), ui.Input{TestID: "address", Value: addr.Get, Disabled: busy.Get, OnChange: func(v string) { addr.Set(v); reset() }, NoAutoCorrect: true},
			ui.Text("访问密钥", 14, ui.Regular, colors.Text), ui.Input{TestID: "key", Value: key.Get, Disabled: busy.Get, OnChange: func(v string) { key.Set(v); reset() }, Masked: true, OnSubmit: func(string) { load() }},
			ui.Button{Text: "加载实例", Busy: busy.Get, OnPress: load, TestID: "load"},
			core.Text{ContentFunc: message.Get, Style: core.Style{FontSize: 14}, StyleFunc: ui.Colored(colors.Muted)}, list,
		}}
	})
	return core.View{StyleFunc: func() core.Style {
		return core.Style{Width: core.Pct(100), Height: core.Pct(100), Padding: core.All(16), Background: cx.Palette().Background, Color: colors.Text()}
	}, Children: []core.Node{body}}
}
