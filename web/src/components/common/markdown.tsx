import { Markdown as KitMarkdown } from "@kentos/components/common/markdown";
import { useRouter } from "@tanstack/react-router";

/**
 * How a link in a document is followed: an in-app path, null for links that
 * cannot be opened here (rendered as text), undefined for external links.
 */
export type LinkResolver = (href: string) => string | null | undefined;

/**
 * Markdown through the kit: AI analysis reports ("report", nested under the
 * page's own headings) and the embedded guides ("doc"). The kit shows raw
 * HTML as text and loads only izci's own images, so a report can neither
 * inject markup nor tell another site who opened it.
 */
export default function Markdown({
  text,
  variant = "report",
  resolveLink,
}: {
  text: string;
  variant?: "report" | "doc";
  resolveLink?: LinkResolver;
}) {
  const router = useRouter();
  return (
    <KitMarkdown
      source={text}
      variant={variant === "doc" ? "document" : "compact"}
      headingOffset={variant === "doc" ? 0 : 2}
      renderLink={({ href, className, children }) => {
        const target = resolveLink?.(href);
        if (target === undefined) return undefined;
        if (target === null) return <span>{children}</span>;
        return (
          <a
            href={target}
            className={className}
            onClick={(e) => {
              if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
              e.preventDefault();
              router.history.push(target);
            }}
          >
            {children}
          </a>
        );
      }}
    />
  );
}
