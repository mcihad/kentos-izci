package otlp

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// OpenTelemetry carries stack traces as the text the runtime prints. They
// are read here, so that such errors group and look like those of an SDK.
// Text in an unknown form leaves the exception without frames; the span
// still has it.

const (
	maxStackText   = 256 << 10
	maxStackFrames = 250
	maxChain       = 10
)

// link is one exception of a chain; frames are newest first, as printed by
// every runtime but Python.
type link struct {
	typ, value string
	frames     []*ingestv1.Frame
}

// exceptionChain returns the exceptions from the root cause to the one that
// was recorded.
func exceptionChain(ex exception, platform string) []*ingestv1.Exception {
	text := ex.stack
	if len(text) > maxStackText {
		text = text[:maxStackText]
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var chain []link // from the recorded exception to the root cause
	switch platform {
	case "dotnet":
		chain = parseDotnet(text)
	case "java", "kotlin":
		chain = parseJava(text)
	case "python":
		chain = parsePython(text)
	case "node", "javascript":
		chain = []link{{frames: parseLines(text, javascriptFrame)}}
	case "go":
		chain = []link{{frames: parseGo(text)}}
	case "php":
		chain = []link{{frames: parsePHP(text)}}
	}
	if len(chain) == 0 {
		chain = []link{{}}
	}
	chain = chain[:min(len(chain), maxChain)]
	// What was recorded names the first one; the text may shorten it.
	chain[0].typ, chain[0].value = firstNonEmpty(ex.typ, chain[0].typ, "Error"), firstNonEmpty(ex.message, chain[0].value)
	out := make([]*ingestv1.Exception, 0, len(chain))
	for _, l := range slices.Backward(chain) {
		e := &ingestv1.Exception{Type: l.typ, Value: l.value}
		if i := strings.LastIndexByte(l.typ, '.'); i > 0 && platform != "go" && !strings.ContainsAny(l.typ, " /") {
			e.Module, e.Type = l.typ[:i], l.typ[i+1:]
			if platform == "dotnet" {
				// .NET SDKs report the full name.
				e.Module, e.Type = "", l.typ
			}
		}
		if frames := l.frames[:min(len(l.frames), maxStackFrames)]; len(frames) > 0 {
			slices.Reverse(frames)
			e.Stacktrace = &ingestv1.Stacktrace{Frames: frames}
		}
		out = append(out, e)
	}
	return out
}

func parseLines(text string, frame func(line string) *ingestv1.Frame) []*ingestv1.Frame {
	var out []*ingestv1.Frame
	for line := range strings.Lines(text) {
		if f := frame(strings.TrimSpace(line)); f != nil {
			out = append(out, f)
		}
	}
	return out
}

func number(s string) uint32 {
	n, _ := strconv.ParseUint(s, 10, 32)
	return uint32(n)
}

func fileFrame(function, module, file, line string) *ingestv1.Frame {
	return &ingestv1.Frame{Function: function, Module: module, AbsPath: file, Filename: path.Base(strings.ReplaceAll(file, "\\", "/")), Lineno: number(line)}
}

var (
	// at Kalem.Orders.Get(Int32 id) in /src/Orders.cs:line 42
	reDotnet = regexp.MustCompile(`^at (.+?)\((.*?)\)(?: in (.+):line (\d+))?$`)
	// at com.example.Orders.get(Orders.java:42)
	reJava = regexp.MustCompile(`^at (?:[^/()]+/)*([\w.$<>]+)\.([\w$<>]+)\(([^:()]*)(?::(\d+))?\)`)
	// File "/src/orders.py", line 42, in get
	rePython = regexp.MustCompile(`^File "(.+?)", line (\d+)(?:, in (.+))?$`)
	// at get (/src/orders.js:42:7), at /src/orders.js:42:7, get@https://…:42:7
	reNode    = regexp.MustCompile(`^at (?:async )?(?:(.+?) \()?(.+?):(\d+):(\d+)\)?$`)
	reFirefox = regexp.MustCompile(`^(.*?)@(.+?):(\d+):(\d+)$`)
	// #0 /src/orders.php(42): App\Orders->get(17)
	rePHP = regexp.MustCompile(`^#\d+ (?:(.+?)\((\d+)\)|\[internal function\]): (.+?)(?:\(.*)?$`)
	// 	/src/orders.go:42 +0x1d
	reGoFile = regexp.MustCompile(`^(.+\.(?:go|s)):(\d+)(?: \+0x[0-9a-f]+)?$`)
	// github.com/example/kalem.(*Orders).Get(0x…)
	reGoFunc = regexp.MustCompile(`^(?:created by )?(\S.*?)(?:\([^()]*\))?(?: in goroutine \d+)?$`)
)

func dotnetFrame(line string) *ingestv1.Frame {
	m := reDotnet.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	module, function := "", m[1]
	if i := strings.LastIndexByte(m[1], '.'); i > 0 {
		module, function = strings.TrimSuffix(m[1][:i], "."), m[1][i+1:]
	}
	if m[3] == "" {
		return &ingestv1.Frame{Function: function + "(" + m[2] + ")", Module: module}
	}
	return fileFrame(function+"("+m[2]+")", module, m[3], m[4])
}

// parseDotnet reads Exception.ToString(): the headers of all exceptions,
// joined by "--->", then the frames of the innermost one, the mark of its
// end, those of the next and so on.
func parseDotnet(text string) []link {
	var chain []link
	var open []int
	header := true
	for line := range strings.Lines(text) {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "at "):
			header = false
			if len(chain) == 0 {
				chain, open = append(chain, link{}), append(open, 0)
			}
			if f := dotnetFrame(t); f != nil && len(open) > 0 {
				i := open[len(open)-1]
				chain[i].frames = append(chain[i].frames, f)
			}
		case strings.HasPrefix(t, "--- End of inner exception stack trace"):
			if len(open) > 1 {
				open = open[:len(open)-1]
			}
		case strings.HasPrefix(t, "--- ") || t == "":
		case strings.HasPrefix(t, "--->") || (header && len(chain) == 0):
			header = true
			for _, part := range strings.Split(strings.TrimPrefix(t, "--->"), " ---> ") {
				typ, value, _ := strings.Cut(strings.TrimSpace(part), ": ")
				chain = append(chain, link{typ: typ, value: value})
				open = append(open, len(chain)-1)
			}
		case header && len(chain) > 0:
			chain[len(chain)-1].value += "\n" + t
		}
	}
	return chain
}

func javaFrame(line string) *ingestv1.Frame {
	m := reJava.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	return &ingestv1.Frame{Function: m[2], Module: m[1], Filename: m[3], Lineno: number(m[4])}
}

// parseJava reads Throwable.printStackTrace: a header and frames per
// exception, the causes introduced by "Caused by:".
func parseJava(text string) []link {
	var chain []link
	suppressed := false
	for line := range strings.Lines(text) {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "at "):
			if f := javaFrame(t); f != nil && !suppressed {
				if len(chain) == 0 {
					chain = append(chain, link{})
				}
				last := &chain[len(chain)-1]
				last.frames = append(last.frames, f)
			}
		case strings.HasPrefix(t, "Suppressed:"):
			suppressed = true
		case strings.HasPrefix(t, "Caused by:"), len(chain) == 0 && t != "":
			suppressed = false
			typ, value, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(t, "Caused by:")), ": ")
			chain = append(chain, link{typ: typ, value: value})
		}
	}
	return chain
}

// parsePython reads traceback.format_exception: the root cause first, frames
// oldest first, the exception after its frames.
func parsePython(text string) []link {
	var chain []link
	var current []*ingestv1.Frame
	code := false
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\n")
		t := strings.TrimSpace(line)
		if m := rePython.FindStringSubmatch(t); m != nil {
			function := m[3]
			if function == "" {
				function = "<module>"
			}
			current, code = append(current, fileFrame(function, "", m[1], m[2])), true
			continue
		}
		indented := strings.HasPrefix(line, " ")
		switch {
		case t == "" || strings.HasPrefix(t, "Traceback (most recent call last)"):
		case indented && code:
			current[len(current)-1].ContextLine, code = line, false
		case !indented && len(current) > 0:
			typ, value, _ := strings.Cut(t, ": ")
			slices.Reverse(current)
			chain, current, code = append(chain, link{typ: typ, value: value, frames: current}), nil, false
		}
	}
	if len(current) > 0 {
		slices.Reverse(current)
		chain = append(chain, link{frames: current})
	}
	slices.Reverse(chain)
	return chain
}

func javascriptFrame(line string) *ingestv1.Frame {
	m := reNode.FindStringSubmatch(line)
	if m == nil {
		if m = reFirefox.FindStringSubmatch(line); m == nil {
			return nil
		}
	}
	f := fileFrame(firstNonEmpty(m[1], "<anonymous>"), "", strings.TrimPrefix(m[2], "file://"), m[3])
	f.Colno = number(m[4])
	return f
}

func parsePHP(text string) []*ingestv1.Frame {
	return parseLines(text, func(line string) *ingestv1.Frame {
		m := rePHP.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		module, function := "", m[3]
		if i := strings.LastIndex(function, "->"); i > 0 {
			module, function = function[:i], function[i+2:]
		} else if i := strings.LastIndex(function, "::"); i > 0 {
			module, function = function[:i], function[i+2:]
		}
		if m[1] == "" {
			return &ingestv1.Frame{Function: function, Module: module}
		}
		return fileFrame(function, module, m[1], m[2])
	})
}

// parseGo reads runtime/debug.Stack: a line with the function, then one with
// its file.
func parseGo(text string) []*ingestv1.Frame {
	var out []*ingestv1.Frame
	function := ""
	for line := range strings.Lines(text) {
		t := strings.TrimSpace(line)
		if m := reGoFile.FindStringSubmatch(t); m != nil {
			if function != "" {
				out = append(out, goFrame(function, m[1], m[2]))
			}
			function = ""
			continue
		}
		function = ""
		if strings.HasPrefix(t, "goroutine ") || t == "" {
			// Only the first goroutine recorded the exception.
			if strings.HasPrefix(t, "goroutine ") && len(out) > 0 {
				break
			}
			continue
		}
		if m := reGoFunc.FindStringSubmatch(t); m != nil {
			function = m[1]
		}
	}
	// The recording itself is not part of the error.
	for i, f := range out {
		if !strings.HasPrefix(f.Module, "runtime") && !strings.HasPrefix(f.Module, "go.opentelemetry.io/otel") {
			return out[i:]
		}
	}
	return out
}

func goFrame(function, file, line string) *ingestv1.Frame {
	module, name := "", function
	slash := strings.LastIndexByte(function, '/')
	if dot := strings.IndexByte(function[slash+1:], '.'); dot >= 0 {
		module, name = function[:slash+1+dot], function[slash+dot+2:]
	}
	return fileFrame(name, module, file, line)
}
