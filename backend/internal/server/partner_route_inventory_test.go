package server

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/setup"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestPartnerRouteInventory 让真实的注册函数报出全部接口，供 tools/partner/inventory.py 对照。
// 用 gin 的注册钩子收集，所以循环注册的别名和 MCP 内部那套私有路由都不会漏；首次安装是另一套，单独收集。
// 只在设置 PARTNER_ROUTES_OUT 时运行。
func TestPartnerRouteInventory(t *testing.T) {
	out := os.Getenv("PARTNER_ROUTES_OUT")
	if out == "" {
		t.Skip("未设置 PARTNER_ROUTES_OUT")
	}
	mode, hook := gin.Mode(), gin.DebugPrintRouteFunc
	t.Cleanup(func() {
		gin.SetMode(mode)
		gin.DebugPrintRouteFunc = hook
	})

	short := func(name string) string { return name[strings.LastIndex(name, "/")+1:] }
	registered := map[string][]string{} // 同一个网址可能登记多次，每次的处理函数分开记
	gin.SetMode(gin.DebugMode)
	gin.DebugPrintRouteFunc = func(method, path, handlerName string, _ int) {
		key := method + "\t" + path
		registered[key] = append(registered[key], short(handlerName))
	}

	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{}}
	fillHandlerPointers(reflect.ValueOf(handlers).Elem())
	fillHandlerPointers(reflect.ValueOf(handlers.Admin).Elem())
	next := func(c *gin.Context) { c.Next() }
	cfg := &config.Config{}
	cfg.Pricing.DataDir = t.TempDir()
	r := gin.New()
	registerRoutes(r, handlers,
		middleware2.JWTAuthMiddleware(next), middleware2.OptionalJWTAuthMiddleware(next),
		middleware2.AdminAuthMiddleware(next), middleware2.APIKeyAuthMiddleware(next),
		middleware2.AuditLogMiddleware(next), middleware2.StepUpAuthMiddleware(next),
		&service.APIKeyService{}, &service.SubscriptionService{}, &service.OpsService{},
		&service.SettingService{}, &service.CompositeRouteResolver{}, cfg, nil)

	var lines []string
	for _, route := range r.Routes() {
		key, name := route.Method+"\t"+route.Path, short(route.Handler)
		lines = append(lines, "http\t"+key+"\t"+name)
		at := slices.Index(registered[key], name)
		require.GreaterOrEqual(t, at, 0, key)
		registered[key] = slices.Delete(registered[key], at, at+1)
	}
	require.NotEmpty(t, lines)
	private := 0
	for key, names := range registered { // 对外的去掉以后，剩下的都是 MCP 内部那套
		for _, name := range names {
			private++
			lines = append(lines, "mcp\t"+key+"\t"+name)
		}
	}
	require.Positive(t, private, "MCP 内部路由没有收集到")

	installer := gin.New()
	setup.RegisterRoutes(installer)
	for _, route := range installer.Routes() {
		lines = append(lines, "setup\t"+route.Method+"\t"+route.Path+"\t"+short(route.Handler))
	}
	require.Contains(t, lines, "setup\tGET\t/setup/status\tsetup.getStatus")
	sort.Strings(lines)
	require.NoError(t, os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	fmt.Printf("接口 %d 个，其中 MCP 内部 %d 个\n", len(lines), private)
}

// fillHandlerPointers 给每个空的处理器指针放一个空对象，只为取得方法名，不会调用它们。
func fillHandlerPointers(v reflect.Value) {
	for i := 0; i < v.NumField(); i++ {
		if field := v.Field(i); field.Kind() == reflect.Pointer && field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
	}
}
