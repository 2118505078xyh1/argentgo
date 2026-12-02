// 独立的 module：冻结的原生前端不参与主模块的依赖图。
// 主模块因此回到真正的 stdlib-only（go.mod 无任何第三方 require）。
// 需要手动构建时：cd frozen-native && go build -o /tmp/argentgo-native .
module example.com/argentgo/frozen-native

go 1.27.3

require github.com/egoist/mygo v0.10.0

require (
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.59.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)
