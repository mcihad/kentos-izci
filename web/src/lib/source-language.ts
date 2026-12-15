import { type Language, languageOf } from "@kentos/components/lib/highlight";

// What the source files of a platform are written in, for frames without a
// telling file name.
const platforms: Record<string, Language> = {
  dotnet: "csharp",
  csharp: "csharp",
  go: "go",
  node: "js",
  javascript: "js",
  typescript: "ts",
  python: "python",
  dart: "dart",
  flutter: "dart",
  rust: "rust",
  java: "java",
  kotlin: "kotlin",
};

/** Language of a source file or bundle address, falling back to the event's platform. */
export function sourceLanguage(filename: string, platform?: string): Language {
  const named = languageOf(filename.split(/[?#]/)[0]);
  if (named !== "plain") return named;
  return (platform ? platforms[platform] : undefined) ?? "plain";
}
