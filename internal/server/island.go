package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"geoclash/internal/app"
	"geoclash/internal/geo"
	"geoclash/internal/store"
)

// ExitSampleView 是一次出口实测，附带国家显示名。
type ExitSampleView struct {
	app.ExitSample
	CountryName string `json:"countryName,omitempty"`
}

// ExitView 是出口监测状态。History 覆盖 app.ExitStatus 中的同名字段
// （encoding/json 中较浅层的字段优先），使 JSON 中只有一份附带显示名的历史。
type ExitView struct {
	app.ExitStatus
	History []ExitSampleView `json:"history"`
}

// IslandView 是 /api/island 的响应，供灵动岛轮询。
type IslandView struct {
	Running    bool           `json:"running"`
	Done       int            `json:"done"`  // 当前这一遍检测已完成的节点数
	Total      int            `json:"total"` // 当前这一遍检测的节点总数
	Synced     bool           `json:"synced"`
	Round      store.Round    `json:"round"`
	Exit       ExitView       `json:"exit"`
	GroupNodes map[string]int `json:"groupNodes"` // 实测分组名 → 节点数
	ClashErr   string         `json:"clashError,omitempty"`
	Notices    []string       `json:"notices,omitempty"`
}

func (s *Server) island(w http.ResponseWriter, _ *http.Request) {
	snap := s.app.Snapshot()
	done, total := s.app.Progress()
	v := IslandView{
		Running: s.app.Running(), Done: done, Total: total, Synced: s.app.Synced(), Round: snap.Round,
		Exit:       ExitView{ExitStatus: s.app.ExitStatus()},
		GroupNodes: map[string]int{}, ClashErr: snap.EnvErr, Notices: snap.Notices,
	}
	v.Exit.History = make([]ExitSampleView, 0, len(v.Exit.ExitStatus.History))
	for _, c := range v.Exit.ExitStatus.History {
		cv := ExitSampleView{ExitSample: c}
		if c.Country != "" {
			cv.CountryName = geo.Flag(c.Country) + " " + geo.Name(c.Country)
		}
		v.Exit.History = append(v.Exit.History, cv)
	}
	for _, g := range snap.Plan.Groups {
		v.GroupNodes[g.Name] = len(g.Members)
	}
	writeJSON(w, http.StatusOK, v)
}

// SelectRequest 是 /api/select 的请求体；Member 为空表示解除 url-test / fallback 组的固定。
type SelectRequest struct {
	Group  string `json:"group"`
	Member string `json:"member"`
}

func (s *Server) selectMember(w http.ResponseWriter, r *http.Request) {
	var req SelectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Group == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体应为 {\"group\": \"…\", \"member\": \"…\"}"})
		return
	}
	err := s.app.SelectMember(r.Context(), req.Group, req.Member)
	switch {
	case errors.Is(err, app.ErrGroupNotAllowed):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]string{"message": "已切换"})
	}
}

func (s *Server) exitCheck(w http.ResponseWriter, _ *http.Request) {
	if err := s.app.TriggerExitCheck(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"message": "已触发出口实测"})
}
