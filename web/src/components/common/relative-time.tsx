import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { RelativeTime as KitRelativeTime, useNow } from "@kentos/components/common/relative-time";
import { toDate } from "@/lib/format";

/**
 * The kit's relative time for protobuf timestamps; a dash when there is none.
 *
 * Most times are of something that has happened, some reported by the clock of
 * another machine. Where that runs ahead, the time reads "az önce", never
 * "birazdan". `upcoming` is for times that may lie ahead: expiries, next runs.
 */
export function RelativeTime({
  value,
  className,
  upcoming = false,
}: {
  value: Timestamp | Date | undefined;
  className?: string;
  upcoming?: boolean;
}) {
  const date = value instanceof Date ? value : toDate(value);
  const now = useNow();
  if (!date) return <span className={className}>—</span>;
  return (
    <KitRelativeTime date={!upcoming && date.getTime() > now ? new Date(now) : date} className={className} />
  );
}
