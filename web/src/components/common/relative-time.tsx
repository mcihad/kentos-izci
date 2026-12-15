import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { RelativeTime as KitRelativeTime } from "@kentos/components/common/relative-time";
import { toDate } from "@/lib/format";

/** The kit's relative time for protobuf timestamps; a dash when there is none. */
export function RelativeTime({
  value,
  className,
}: {
  value: Timestamp | Date | undefined;
  className?: string;
}) {
  const date = value instanceof Date ? value : toDate(value);
  if (!date) return <span className={className}>—</span>;
  return <KitRelativeTime date={date} className={className} />;
}
