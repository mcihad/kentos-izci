import type { TableExportLoad } from "@kentos/components/common/table-export";

/** The most records a list saves into one file; past it the menu asks to narrow the list. */
export const maxExportRows = 10_000;

/** One page of a cursor list. */
type Page<T> = { rows: readonly T[]; next: string };

/**
 * Reads a cursor list to its end, for "Dışa aktar": the table on the screen
 * holds only the pages that were scrolled to. One page is asked for at a time,
 * and the reading stops with one more record than a file may have, which tells
 * the table that there are too many.
 */
export async function loadEveryPage<T>(
  load: TableExportLoad,
  page: (token: string, signal: AbortSignal) => Promise<Page<T>>,
  max = maxExportRows,
): Promise<T[]> {
  const out: T[] = [];
  let token = "";
  do {
    load.signal.throwIfAborted();
    const { rows, next } = await page(token, load.signal);
    out.push(...rows);
    load.onProgress(out.length);
    // The same cursor again would never end.
    token = next === token ? "" : next;
  } while (token && out.length <= max);
  return out;
}
