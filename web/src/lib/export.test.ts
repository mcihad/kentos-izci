import { expect, test, vi } from "vitest";
import { loadEveryPage } from "./export";

const load = (signal = new AbortController().signal) => ({ signal, onProgress: vi.fn() });

test("reads every page of a cursor list, in order", async () => {
  const pages: Record<string, { rows: number[]; next: string }> = {
    "": { rows: [1, 2], next: "a" },
    a: { rows: [3], next: "b" },
    b: { rows: [4, 5], next: "" },
  };
  const l = load();
  const rows = await loadEveryPage(l, async (token) => pages[token] ?? { rows: [], next: "" });
  expect(rows).toEqual([1, 2, 3, 4, 5]);
  expect(l.onProgress.mock.calls.map(([n]) => n)).toEqual([2, 3, 5]);
});

test("stops once a file cannot hold more", async () => {
  const page = vi.fn(async (token: string) => ({ rows: [1, 2, 3], next: `${token}x` }));
  expect((await loadEveryPage(load(), page, 5)).length).toBe(6);
  expect(page).toHaveBeenCalledTimes(2);
});

test("stops when the reader does", async () => {
  const stop = new AbortController();
  const page = vi.fn(async () => {
    stop.abort();
    return { rows: [1], next: "more" };
  });
  await expect(loadEveryPage(load(stop.signal), page)).rejects.toThrow();
  expect(page).toHaveBeenCalledTimes(1);
});
