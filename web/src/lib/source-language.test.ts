import { describe, expect, it } from "vitest";
import { sourceLanguage } from "./source-language";

describe("sourceLanguage", () => {
  it("reads the file name, also of a bundle address", () => {
    expect(sourceLanguage("Services/OrderService.cs", "node")).toBe("csharp");
    expect(sourceLanguage("https://kalem.test/assets/index.js?v=3#L1")).toBe("js");
    expect(sourceLanguage("lib/main.dart")).toBe("dart");
  });

  it("falls back to the platform", () => {
    expect(sourceLanguage("", "dotnet")).toBe("csharp");
    expect(sourceLanguage("app:///main", "flutter")).toBe("dart");
    expect(sourceLanguage("unknown", "cobol")).toBe("plain");
  });
});
