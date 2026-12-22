import { expect, it } from "vitest";

const sources = import.meta.glob<string>("/src/**/*.tsx", { query: "?raw", import: "default", eager: true });

// In a grid of its own the taller of two fields pulls the other apart: labels
// and controls no longer line up. FieldRow and the kit's FormSection keep them level.
it("puts fields side by side only with FieldRow or FormSection", () => {
  expect(Object.keys(sources).length).toBeGreaterThan(100);
  const own = /<\w+[^>]*className=[^>]*grid-cols-(?!1")[^>]*>\s*(\{[^<]*)?<(Field|CheckField)\b/;
  expect(Object.keys(sources).filter((path) => own.test(sources[path] ?? ""))).toEqual([]);
});
