import type { Language } from "@kentos/components/lib/highlight";
import type { GetIngestEndpointsResponse } from "@/gen/izci/api/v1/project_pb";

export type Snippet = { id: string; label: string; language: Language; intro?: string; code: string };

/** Ready-to-paste setup code for each supported way of sending events. */
export function setupSnippets(ep: GetIngestEndpointsResponse): Snippet[] {
  const base = ep.baseUrl;
  const dsn = ep.sentryDsnTemplate.replace("<key>", "<anahtar>");
  const body = JSON.stringify(
    {
      event: {
        level: "LEVEL_ERROR",
        environment: "production",
        release: "1.4.2",
        customer: { id: "sivas-belediyesi", name: "Sivas Belediyesi" },
        user: { id: "1042", email: "ayse.yilmaz@example.com" },
        exceptions: [{ type: "TimeoutException", value: "SMS provider did not answer in 30 s" }],
      },
    },
    null,
    2,
  );
  return [
    {
      id: "go",
      label: "Go",
      language: "go",
      intro: "İzci Go SDK'sı paniği, hata zincirini, isteği ve sunucu kaynak kullanımını otomatik toplar.",
      code: `// go get github.com/mcihad/kentos-izci/sdk/go
import izci "github.com/mcihad/kentos-izci/sdk/go"

func main() {
	if err := izci.Init(izci.Options{
		Endpoint:     "${base}",
		Key:          os.Getenv("IZCI_KEY"),
		Environment:  "production",
		Release:      "1.4.2",
		CustomerID:   "sivas-belediyesi",
		CustomerName: "Sivas Belediyesi",
	}); err != nil {
		log.Fatal(err)
	}
	defer izci.Close(3 * time.Second)

	// Report panics and 5xx responses of an HTTP server.
	handler := izcihttp.New(izcihttp.Options{}).Handle(mux)
	log.Fatal(http.ListenAndServe(":8080", handler))
}

// Anywhere else:
izci.CaptureError(err)`,
    },
    {
      id: "dotnet",
      label: ".NET",
      language: "csharp",
      intro:
        "Sentry .NET SDK'sını İzci'ye yönlendirin. Müşteri ve kiracı etiketleri İzci'de ayrı alanlara dönüşür.",
      code: `// dotnet add package Sentry.AspNetCore
builder.WebHost.UseSentry(o =>
{
    o.Dsn = "${dsn}";
    o.Environment = "production";
    o.Release = "1.4.2";
    o.TracesSampleRate = 1.0; // request timings and steps
    o.EnableLogs = true;      // ILogger lines beside them
});

// Per request, for example in a middleware:
SentrySdk.ConfigureScope(scope =>
{
    scope.SetTag("customer", "sivas-belediyesi");
    scope.SetTag("customer_name", "Sivas Belediyesi");
    scope.SetTag("tenant", tenantId);
});`,
    },
    {
      id: "node",
      label: "Node.js",
      language: "ts",
      intro: "Sentry Node SDK'sı İzci ile olduğu gibi çalışır; yalnızca DSN değişir.",
      code: `// npm install @sentry/node
import * as Sentry from "@sentry/node";

Sentry.init({
  dsn: "${dsn}",
  environment: "production",
  release: "1.4.2",
  tracesSampleRate: 1.0, // request timings and steps
  integrations: [Sentry.consoleLoggingIntegration({ levels: ["warn", "error"] })],
});

Sentry.setTag("customer", "sivas-belediyesi");
Sentry.setTag("customer_name", "Sivas Belediyesi");
Sentry.setAttribute("customer", "sivas-belediyesi"); // for timings and logs`,
    },
    {
      id: "browser",
      label: "Tarayıcı",
      language: "ts",
      intro: "Tarayıcıdan gönderim için anahtarın izin verilen kaynaklarına uygulamanızın adresini ekleyin.",
      code: `// npm install @sentry/browser
import * as Sentry from "@sentry/browser";

Sentry.init({
  dsn: "${dsn}",
  environment: "production",
  release: "1.4.2",
  integrations: [Sentry.browserTracingIntegration()],
  tracesSampleRate: 1.0, // page loads and requests
});

Sentry.setUser({ id: user.id, email: user.email });
Sentry.setTag("customer", tenant.key);
Sentry.setAttribute("customer", tenant.key); // for timings and logs`,
    },
    {
      id: "python",
      label: "Python",
      language: "python",
      intro: "Sentry Python SDK'sı İzci ile olduğu gibi çalışır.",
      code: `# pip install sentry-sdk
import logging

import sentry_sdk
from sentry_sdk.integrations.logging import LoggingIntegration

sentry_sdk.init(
    dsn="${dsn}",
    environment="production",
    release="1.4.2",
    traces_sample_rate=1.0,  # request timings and steps
    # Log lines beside them; those from ERROR up are reported as errors
    integrations=[LoggingIntegration(event_level=logging.ERROR)],
)
sentry_sdk.set_tag("customer", "sivas-belediyesi")
sentry_sdk.set_attribute("customer", "sivas-belediyesi")  # for timings and logs`,
    },
    {
      id: "flutter",
      label: "Flutter",
      language: "dart",
      intro: "Sentry Flutter SDK'sı mobil ve masaüstü uygulamalardan gönderir.",
      code: `// flutter pub add sentry_flutter
await SentryFlutter.init(
  (options) {
    options.dsn = '${dsn}';
    options.environment = 'production';
    options.release = '1.4.2';
    options.tracesSampleRate = 1.0; // screen loads and requests
  },
  appRunner: () => runApp(const App()),
);

Sentry.configureScope((scope) => scope.setTag('customer', 'sivas-belediyesi'));
// For timings and logs:
Sentry.setAttributes({'customer': SentryAttribute.string('sivas-belediyesi')});`,
    },
    {
      id: "curl",
      label: "HTTP (JSON)",
      language: "bash",
      intro: "SDK'sı olmayan her dil Connect protokolüyle düz JSON gönderebilir.",
      code: `curl ${base}/izci.ingest.v1.IngestService/SendEvent \\
  -H "Authorization: Bearer $IZCI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '${body}'`,
    },
    {
      id: "grpc",
      label: "gRPC",
      language: "bash",
      intro: `Yerel gRPC istemcileri ${ep.grpcTarget} adresine ${ep.grpcTls ? "TLS ile" : "şifresiz HTTP/2 ile"} bağlanır. İstemcileri proto dosyalarından üretebilirsiniz.`,
      code: `buf curl --schema proto --protocol grpc${ep.grpcTls ? "" : " --http2-prior-knowledge"} \\
  -H "authorization: Bearer $IZCI_KEY" \\
  -d '${body}' \\
  ${base}/izci.ingest.v1.IngestService/SendEvent`,
    },
  ];
}
