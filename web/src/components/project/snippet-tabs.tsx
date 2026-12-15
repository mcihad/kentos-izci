import { CodeBlock } from "@kentos/components/common/code-block";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@kentos/components/ui/tabs";
import { useState } from "react";
import type { Snippet } from "./snippets";

/** The same step for several languages or build tools: a tab for each, a sentence and the code to paste. */
export function SnippetTabs({
  label,
  snippets,
  initial,
}: {
  /** What the tabs choose between, for screen readers. */
  label: string;
  snippets: Snippet[];
  /** Id of the snippet shown first. */
  initial: string;
}) {
  const [active, setActive] = useState(() =>
    snippets.some((s) => s.id === initial) ? initial : (snippets[0]?.id ?? ""),
  );
  return (
    <Tabs value={active} onValueChange={setActive} className="min-w-0 gap-4">
      <TabsList variant="line" aria-label={label}>
        {snippets.map((s) => (
          <TabsTrigger key={s.id} value={s.id}>
            {s.label}
          </TabsTrigger>
        ))}
      </TabsList>
      {snippets.map((s) => (
        <TabsContent key={s.id} value={s.id} className="grid min-w-0 grid-cols-1 gap-3">
          {s.intro ? <p className="text-muted-foreground text-sm leading-relaxed">{s.intro}</p> : null}
          <CodeBlock code={s.code} language={s.language} lineNumbers={false} maxHeight="34rem" />
        </TabsContent>
      ))}
    </Tabs>
  );
}
