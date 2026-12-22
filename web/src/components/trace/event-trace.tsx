import { useQuery } from "@connectrpc/connect-query";
import { Button } from "@kentos/components/ui/button";
import { Link } from "@tanstack/react-router";
import { EventSection } from "@/components/event/parts";
import { TraceService } from "@/gen/izci/api/v1/trace_pb";
import { toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { TraceView } from "./trace-view";

const settled = 2 * 60_000;

/**
 * What the request of an event did, when its application sends traces or
 * logs. Without any there is nothing to say, so nothing is shown.
 */
export function EventTrace({
  traceId,
  eventId,
  receivedAt,
}: {
  traceId: string;
  eventId: string;
  receivedAt: Parameters<typeof toDate>[0];
}) {
  const org = useOrg();
  const q = useQuery(
    TraceService.method.getTrace,
    { traceId },
    {
      staleTime: 60_000,
      // SDKs send the steps when the request ends, after its error.
      refetchInterval: (s) => {
        const age = Date.now() - (toDate(receivedAt)?.getTime() ?? 0);
        return s.state.data?.spans.length === 0 && age < settled ? 10_000 : false;
      },
    },
  );
  const trace = q.data;
  const others = trace?.errors.some((e) => e.eventId !== eventId);
  if (!trace || (trace.spans.length === 0 && trace.logs.length === 0 && !others)) return null;
  return (
    <EventSection
      title="İstek akışı"
      aside={
        <Button variant="outline" size="sm" asChild>
          <Link to="/o/$org/traces/$traceId" params={{ org: org.slug, traceId }}>
            Ayrı sayfada aç
          </Link>
        </Button>
      }
    >
      <TraceView trace={trace} currentEvent={eventId} />
    </EventSection>
  );
}
