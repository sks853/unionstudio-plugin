package server

import (
	"unionstudio/platform/httpserver"
)

// KernelRoutes 把引擎接口挂到内核的 mux 上。
//
// 只交出接口：页面、静态资源、首页归内核壳负责，引擎不再自带整页。
// 每条都套一层 CORS —— /v1 是给网页版聊天前端直接调的，跨源请求不能被浏览器拦掉。
func (s *Server) KernelRoutes() []httpserver.Route {
	defs := s.routeDefs()
	out := make([]httpserver.Route, 0, len(defs))
	for _, d := range defs {
		out = append(out, httpserver.Route{
			Method:  d.method,
			Pattern: d.pattern,
			Handler: withCORS(d.h).ServeHTTP,
		})
	}
	return out
}
