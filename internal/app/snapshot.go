package app

import (
	"net"
	"os"
	"path/filepath"
	"runtime"

	"geoclash/internal/discover"
	"geoclash/internal/plan"
	"geoclash/internal/verge"
)

// buildSnapshot 根据当前状态生成快照：分组、provider 内容、脚本区块。
func (a *App) buildSnapshot(env *discover.Env, envErr error, roundErrs []string) *Snapshot {
	nodes := a.store.Nodes()
	p := plan.Build(a.cfg, nodes, a.store.Order())
	s := &Snapshot{
		Plan:      p,
		Providers: map[string][]byte{},
		Env:       env,
		Nodes:     nodes,
		Round:     a.store.Round(),
		Notices:   append([]string(nil), roundErrs...),
	}
	if envErr != nil {
		s.EnvErr = envErr.Error()
	}
	for i := range p.Groups {
		g := &p.Groups[i]
		if len(g.Members) == 0 {
			continue
		}
		y, err := plan.ProviderYAML(g)
		if err != nil {
			a.log.Printf("生成 provider %s 失败：%v", g.ID, err)
			continue
		}
		s.Providers[g.ID] = y
	}
	block, err := verge.Block(a.blockData(p))
	if err != nil {
		a.log.Printf("生成脚本区块失败：%v", err)
	}
	s.Block, s.BlockHash = block, verge.Hash(block)
	return s
}

// blockData 返回当前分组对应的脚本区块数据。
func (a *App) blockData(p *plan.Plan) verge.Data {
	d := verge.Data{
		Base:             "http://" + a.publicAddr(),
		Prefix:           verge.ProviderPrefix,
		Selector:         a.cfg.SelectorName,
		Processes:        processNames(),
		ProviderInterval: 3600,
		PathDir:          "./geoclash",
		Attach: verge.Attach{
			Mode:    a.cfg.AttachTo.Mode,
			Groups:  a.cfg.AttachTo.Groups,
			Exclude: a.cfg.AttachExclude,
		},
	}
	for _, g := range p.Groups {
		d.Groups = append(d.Groups, verge.GroupDef{
			ID: g.ID, Name: g.Name, Type: string(g.Type), URL: g.TestURL, Interval: g.Interval, Tolerance: g.Tolerance,
		})
	}
	return d
}

// BlockData 供命令行预览使用。
func (a *App) BlockData() verge.Data { return a.blockData(a.Snapshot().Plan) }

// publicAddr 把监听地址转换为 Clash 可以访问的地址。
func (a *App) publicAddr() string {
	host, port, err := net.SplitHostPort(a.cfg.Listen)
	if err != nil {
		return a.cfg.Listen
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// processNames 返回 PROCESS-NAME 规则中使用的进程名：当前可执行文件名，以及标准名称。
func processNames() []string {
	std := "geoclash"
	if runtime.GOOS == "windows" {
		std += ".exe"
	}
	names := []string{std}
	if exe, err := os.Executable(); err == nil {
		if b := filepath.Base(exe); b != std {
			names = append(names, b)
		}
	}
	return names
}
