package otlp

import (
	"fmt"
	"strings"
	"testing"

	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// brief renders a chain as "type: value [function@file:line module, …]", one
// exception per line.
func brief(list []*ingestv1.Exception) string {
	var out []string
	for _, e := range list {
		var frames []string
		for _, f := range e.GetStacktrace().GetFrames() {
			frames = append(frames, fmt.Sprintf("%s|%s@%s:%d", f.GetModule(), f.GetFunction(), f.GetFilename(), f.GetLineno()))
		}
		out = append(out, fmt.Sprintf("%s|%s: %s [%s]", e.GetModule(), e.GetType(), e.GetValue(), strings.Join(frames, ", ")))
	}
	return strings.Join(out, "\n")
}

func TestExceptionChain(t *testing.T) {
	for _, tc := range []struct {
		platform string
		ex       exception
		want     string
	}{
		{"dotnet", exception{typ: "System.InvalidOperationException", message: "Sipariş onaylanamadı", stack: "System.InvalidOperationException: Sipariş onaylanamadı\r\n" +
			" ---> System.ArgumentException: Bilinmeyen ürün: 7\r\n   at Kalem.Stock.Find(Int32 id) in /src/Stock.cs:line 17\r\n" +
			"   --- End of inner exception stack trace ---\r\n   at Kalem.Orders.Approve(Int32 id) in /src/Orders.cs:line 42\r\n" +
			"--- End of stack trace from previous location ---\r\n   at Microsoft.AspNetCore.Routing.EndpointMiddleware.Invoke(HttpContext context)"},
			"|System.ArgumentException: Bilinmeyen ürün: 7 [Kalem.Stock|Find(Int32 id)@Stock.cs:17]\n" +
				"|System.InvalidOperationException: Sipariş onaylanamadı [Microsoft.AspNetCore.Routing.EndpointMiddleware|Invoke(HttpContext context)@:0, Kalem.Orders|Approve(Int32 id)@Orders.cs:42]"},
		{"java", exception{typ: "com.example.OrderException", message: "failed", stack: "com.example.OrderException: failed\n\tat com.example.Orders.approve(Orders.java:42)\n" +
			"\tat java.base/java.lang.Thread.run(Thread.java:1583)\n\tSuppressed: java.lang.Error: x\n\t\tat com.example.No.no(No.java:1)\nCaused by: java.lang.NullPointerException: id\n\tat com.example.Stock.find(Stock.java:17)\n\t... 1 more\n"},
			"java.lang|NullPointerException: id [com.example.Stock|find@Stock.java:17]\ncom.example|OrderException: failed [java.lang.Thread|run@Thread.java:1583, com.example.Orders|approve@Orders.java:42]"},
		{"python", exception{typ: "RuntimeError", message: "failed", stack: "Traceback (most recent call last):\n  File \"/src/stock.py\", line 17, in find\n    return rows[0]\n           ~~~~^^^\n" +
			"IndexError: list index out of range\n\nThe above exception was the direct cause of the following exception:\n\nTraceback (most recent call last):\n  File \"/src/app.py\", line 3, in <module>\n    main()\n" +
			"  File \"/src/orders.py\", line 42, in approve\n    raise RuntimeError(\"failed\") from e\nRuntimeError: failed\n"},
			"|IndexError: list index out of range [|find@stock.py:17]\n|RuntimeError: failed [|<module>@app.py:3, |approve@orders.py:42]"},
		{"node", exception{typ: "TypeError", message: "x is undefined", stack: "TypeError: x is undefined\n    at approve (/src/orders.js:42:7)\n    at async Server.handle (file:///src/server.js:9:3)\n    at node:internal/main:1:1"},
			"|TypeError: x is undefined [|<anonymous>@main:1, |Server.handle@server.js:9, |approve@orders.js:42]"},
		{"go", exception{typ: "*errors.errorString", message: "order was not found", stack: "goroutine 1 [running]:\nruntime/debug.Stack()\n\t/usr/local/go/src/runtime/debug/stack.go:26 +0x64\n" +
			"go.opentelemetry.io/otel/sdk/trace.recordStackTrace()\n\t/go/pkg/mod/go.opentelemetry.io/otel/sdk@v1/trace/span.go:1 +0x2c\n" +
			"github.com/mcihad/kalem/orders.(*Service).Approve(0x140, {0x1, 0x2})\n\t/src/orders/service.go:42 +0x1d\nmain.main()\n\t/src/main.go:9 +0x20\n"},
			"|*errors.errorString: order was not found [main|main@main.go:9, github.com/mcihad/kalem/orders|(*Service).Approve@service.go:42]"},
		{"php", exception{typ: "App\\OrderException", message: "failed", stack: "#0 /src/orders.php(42): App\\Orders->approve(17)\n#1 [internal function]: App\\Kernel::run()\n#2 {main}"},
			"|App\\OrderException: failed [App\\Kernel|run@:0, App\\Orders|approve@orders.php:42]"},
		{"ruby", exception{message: "failed", stack: "orders.rb:42:in `approve'"}, "|Error: failed []"},
		{"dotnet", exception{typ: "X", message: "no stack"}, "|X: no stack []"},
	} {
		if got := brief(exceptionChain(tc.ex, tc.platform)); got != tc.want {
			t.Errorf("%s\n got %s\nwant %s", tc.platform, got, tc.want)
		}
	}
}

func FuzzExceptionChain(f *testing.F) {
	f.Add("X: y\n ---> Z\n at a(b) in c:line 1\n --- End of inner exception stack trace ---")
	f.Add("File \"a\", line 1\n  x\nE: v")
	f.Add("goroutine 1\na.b()\n\t/x.go:1")
	f.Fuzz(func(t *testing.T, stack string) {
		for _, p := range []string{"dotnet", "java", "python", "node", "go", "php", ""} {
			if len(exceptionChain(exception{typ: "T", stack: stack}, p)) == 0 {
				t.Fatal("the exception was lost")
			}
		}
	})
}
