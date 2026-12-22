import { create } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { SpanSchema, TraceErrorSchema } from "@/gen/izci/api/v1/trace_pb";
import {
  formatFailureRate,
  formatLatency,
  formatOffset,
  requestOutcome,
  stepKind,
  timeByKind,
  traceRows,
} from "./trace";

const base = 1_790_000_000_000;
const span = (id: string, parentId: string, from: number, ms: number, op = "", name = id) =>
  create(SpanSchema, {
    id,
    parentId,
    op,
    name,
    startedAt: timestampFromMs(base + from),
    duration: durationFromMs(ms),
  });
const outline = (spans: ReturnType<typeof span>[], errors: { spanId: string }[] = []) =>
  traceRows({ spans, errors: errors.map((e) => create(TraceErrorSchema, e)) }).rows.map(
    (r) => `${"-".repeat(r.depth)}${r.span.name}${r.group ? `×${r.group.length}` : ""}`,
  );

describe("traceRows", () => {
  it("writes children below their parent", () => {
    const spans = [
      span("a", "", 0, 100),
      span("b", "a", 5, 20),
      span("d", "a", 50, 10),
      span("c", "b", 6, 5),
    ];
    expect(outline(spans)).toEqual(["a", "-b", "--c", "-d"]);
    const { total, rows } = traceRows({ spans, errors: [] });
    expect(total).toBe(100);
    expect(rows[3]).toMatchObject({ offset: 50, duration: 10 });
  });
  it("keeps steps whose parent is missing or that form a loop", () => {
    expect(outline([span("a", "gone", 0, 10), span("b", "c", 1, 1), span("c", "b", 2, 1)])).toEqual([
      "a",
      "b",
      "-c",
    ]);
    expect(outline([])).toEqual([]);
  });
  it("folds equal steps that follow each other, but not one with an error", () => {
    const many = [1, 2, 3, 4, 5].map((n) => span(`q${n}`, "a", n * 10, 5, "db.query", "SELECT 1"));
    const { rows } = traceRows({ spans: [span("a", "", 0, 100), ...many], errors: [] });
    expect(rows[1]).toMatchObject({ offset: 10, duration: 45 });
    expect(outline([span("a", "", 0, 100), ...many])).toEqual(["a", "-SELECT 1×5"]);
    expect(outline([span("a", "", 0, 100), ...many], [{ spanId: "q5" }])).toEqual([
      "a",
      "-SELECT 1×4",
      "-SELECT 1",
    ]);
    expect(outline(many.slice(0, 3))).toHaveLength(3);
  });
});

describe("timeByKind", () => {
  it("counts overlapping steps once", () => {
    const spans = [
      span("a", "", 0, 100, "http.server"),
      span("b", "a", 0, 30, "db.query"),
      span("c", "a", 10, 30, "db.query"),
      span("d", "a", 60, 10, "db"),
    ];
    expect(timeByKind(spans)).toEqual([
      { kind: "app", count: 1, ms: 100 },
      { kind: "db", count: 3, ms: 50 },
    ]);
  });
  it("knows the words of both protocols", () => {
    expect(
      ["db.sql.query", "http.client", "queue.publish", "pageload", "http.server", ""].map(stepKind),
    ).toEqual(["db", "http", "queue", "ui", "app", "app"]);
  });
});

describe("formats", () => {
  it("shows durations with useful precision", () => {
    expect([0, 0.01, 0.42, 9.96, 128.4, 999.7, 1420, 61_000].map(formatLatency)).toEqual([
      "0 ms",
      "<0,1 ms",
      "0,4 ms",
      "10 ms",
      "128 ms",
      "1 sn",
      "1,42 sn",
      "1 dk 1 sn",
    ]);
  });
  it("shows the time since the start", () => {
    expect(formatOffset(timestampFromMs(base + 12), base)).toBe("+12 ms");
    expect(formatOffset(timestampFromMs(base - 5), base)).toBe("−5 ms");
  });
  it("does not call a failed request 200", () => {
    expect([requestOutcome(true, 200), requestOutcome(true, 503), requestOutcome(false, 404)]).toEqual([
      { label: "Hatalı", tone: "danger" },
      { label: "503", tone: "danger" },
      { label: "404", tone: "warning" },
    ]);
  });
  it("never rounds failures away", () => {
    expect(formatFailureRate(0n, 10n)).toBe("%0");
    expect(formatFailureRate(1n, 100_000n)).toBe("<%0,01");
    expect(formatFailureRate(4n, 1000n)).toBe("%0,4");
    expect(formatFailureRate(1n, 8n)).toBe("%12,5");
    expect(formatFailureRate(0n, 0n)).toBe("—");
  });
});
