# Performans, istek akışı ve loglar

Hata kaydı neyin bozulduğunu söyler. **İstek akışı** o sırada neler olduğunu gösterir: istek hangi veritabanı sorgularını çalıştırdı, hangi servisleri çağırdı, hangisi ne kadar sürdü, uygulama o arada ne logladı. **Performans** sayfası da aynı veriyi toplu gösterir: hangi işlem yavaş, hangisi sık hata veriyor, hangi müşteride.

Veri iki yoldan gelir:

- **Sentry SDK'ları:** DSN dışında bir şey gerekmez; izlemeyi SDK'nın kendi ayarıyla açarsınız.
- **OpenTelemetry:** OTLP gönderen her uygulama ve toplayıcı (collector), Sentry SDK'sı olmadan da bağlanır.

Bu veriler hatalardan ayrı bir kuyrukta işlenir, ayrı sınırları ve kotası vardır. Sunucu yoğunlaşınca önce bunlar atılır; hata kaydı ve hata kotası hiç etkilenmez.

## Sentry SDK'sıyla

| SDK | İzleme | Loglar |
|---|---|---|
| .NET | `o.TracesSampleRate = 1.0;` | `o.EnableLogs = true;` (`ILogger` kayıtları) |
| JavaScript | `tracesSampleRate: 1.0`; tarayıcıda ayrıca `integrations: [Sentry.browserTracingIntegration()]` | `integrations: [Sentry.consoleLoggingIntegration({ levels: ["warn", "error"] })]`; 10 ve öncesinde ayrıca `enableLogs: true` |
| Python | `traces_sample_rate=1.0` | `integrations=[LoggingIntegration(event_level=logging.ERROR)]`; 2.68–2.x sürümlerinde `LoggingIntegration(capture_sentry_logs=True)`, daha eskilerde `enable_logs=True` |
| Flutter, Dart | `options.tracesSampleRate = 1.0;` | Ayar gerekmez; `Sentry.logger` kullanılınca gider. 9 ve öncesinde `options.enableLogs = true;` gerekir (10'da bu ayar kaldırıldı) |
| Go (`sentry-go`) | `EnableTracing: true, TracesSampleRate: 1.0` | Ayar gerekmez; `sentry.NewLogger` ya da `slog` bağlantısı kullanılınca gider |

**Örnekleme oranını 1,0 bırakın.** Neyin uzun süre saklanacağına İzci karar verir: hatalı ve yavaş istekleri tutar, sıradan olanların çoğunu iki gün sonra siler. SDK ise kararı istek başlarken, sonucu bilmeden verir; oranı düşürürseniz hatalı isteklerin akışı da o oranda eksik kalır. Oranı yalnız [sınırlara](#sınırlar) takılıyorsanız düşürün.

Müşteri ve tenant, hatalardaki [etiketlerden](sentry.md#müşteri-ve-tenant) okunur. **Yeni SDK'lar etiketleri yalnız hatalara ekler:** `@sentry/*` 11, `sentry-sdk` 3 ve `sentry_flutter` 10 (ayrıca bütün sürümlerin logları) için aynı bilgiyi öznitelik olarak da verin, yoksa Performans sayfasında müşteri boş kalır:

```js
Sentry.setTag("customer", "sivas-belediyesi");       // hatalar
Sentry.setAttribute("customer", "sivas-belediyesi"); // istekler ve loglar
```

```python
sentry_sdk.set_tag("customer", "sivas-belediyesi")
sentry_sdk.set_attribute("customer", "sivas-belediyesi")
```

```dart
Sentry.configureScope((s) => s.setTag('customer', 'sivas-belediyesi'));
Sentry.setAttributes({'customer': SentryAttribute.string('sivas-belediyesi')});
```

SDK bir sayfaya ya da isteğe yalnız "Pageload" veya "GET" gibi genel bir ad verdiyse İzci adı adresten çıkarır ve içindeki kimlikleri gizler: `GET /borc/{id}`.

Sentry SDK'sının OpenTelemetry kipi de (.NET'te `UseOtlp()`, Python'da `OTLPIntegration`) çalışır; SDK, OTLP adresini DSN'den kendisi bulur.

## OpenTelemetry ile

Uygulamanın OTLP dışa aktarıcısını İzci'nin adresine yönlendirin ve projenin ingest anahtarını başlık olarak verin. Hazır değerler **Projeler › proje › Performans ve loglar** sayfasındadır.

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=https://izci.example.com
OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
OTEL_EXPORTER_OTLP_HEADERS=x-izci-key=izk_…
OTEL_SERVICE_NAME=harita
OTEL_RESOURCE_ATTRIBUTES=service.version=1.2.0,deployment.environment.name=production
```

| Yol | Veri |
|---|---|
| `POST /v1/traces` | Adımlar (span) |
| `POST /v1/logs` | Loglar |
| `POST /v1/metrics` | Hata vermeden kabul edilir, **saklanmaz** |
| gRPC `TraceService`, `LogsService`, `MetricsService` | Aynı veriler, aynı adres ve port |
| `/api/{proje}/integration/otlp/v1/traces` ve `…/logs` | Sentry SDK'larının DSN'den oluşturduğu adresler |

Gövde protobuf ya da JSON olabilir, `gzip`, `deflate`, `br` ya da `zstd` ile sıkıştırılabilir. Anahtar `x-izci-key` ya da `Authorization: Bearer izk_…` başlığıyla gönderilir. gRPC'de ters vekilin h2c ile bağlanması gerekir ([İşletim](operasyon.md#ters-vekil)).

**OpenTelemetry Collector:**

```yaml
exporters:
  otlphttp/izci:
    endpoint: https://izci.example.com
    headers:
      x-izci-key: ${env:IZCI_KEY}
service:
  pipelines:
    traces:
      exporters: [otlphttp/izci]
    logs:
      exporters: [otlphttp/izci]
```

Bir anahtar tek bir projeye aittir. Birden çok uygulamayı ayrı projelerde görmek için her birine kendi anahtarını verin.

| OpenTelemetry özniteliği | İzci'de |
|---|---|
| `service.name` | Uygulama adı |
| `service.version` | Sürüm |
| `deployment.environment.name` | Ortam (yoksa `production`) |
| `host.name` | Sunucu |
| `customer.id` ya da `customer` (kaynakta ya da adımda) | Müşteri |
| `tenant.id` ya da `tenant` | Tenant |

### İstisnalardan hata kaydı

Doğrudan İzci adresine (`/v1/…` ya da gRPC) gelen istisnalar **hata kaydı açar**: hatayla biten bir adımın üzerindeki `exception` olayı ve `error` düzeyinden başlayan loglardaki istisnalar. Aynı istekte birkaç adımdan geçen ya da hem adımda hem logda yazılan istisna bir kez sayılır. Kayıtlar diğer hatalar gibi gruplanır, uyarı kurallarına girer ve hata kotasından düşer.

Sentry SDK'larının adreslerinden gelen istisnalar kayıt açmaz, çünkü SDK hatayı zaten ayrıca gönderir. Uygulamanız hem OpenTelemetry hem bir Sentry ya da İzci SDK'sı kullanıyorsa proje ayarındaki **İstisnalardan hata kaydı aç** seçeneğini kapatın; yoksa aynı hata iki kez görünür.

## İstek akışı

Hatanın sayfasında, aynı istekten veri geldiyse **İstek akışı** bölümü çıkar: adımlar başlangıç zamanına göre çizilir, altında o isteğin logları durur. İstek birden çok uygulamadan geçtiyse hepsi tek akışta görünür; bunun için uygulamaların aynı organizasyonda olması yeter.

- Art arda gelen dört ve daha çok eşdeğer adım tek satırda toplanır: `6 kez SELECT ad FROM ekler WHERE belge_id = ?`. Döngü içinde tekrarlanan sorgular (N+1) böyle hemen belli olur.
- Bir adıma tıklayınca sorgunun tamamı, süresi ve öznitelikleri açılır.
- Sonucu **HTTP durum kodu** belirler: 500 ve üstü hatalı sayılır, 4xx sayılmaz. Uygulama yakalanmamış bir istisnayı 200 koduyla bildirirse adımın kendi durumu esas alınır.

## Performans sayfası

Her işlem (`GET /api/belge/{id}`, bir kuyruk işi, bir sayfa yüklemesi) için istek sayısı, ortanca süre, %95 süresi ve hata oranı gösterilir. Projeye, ortama ve müşteriye göre süzebilirsiniz. İşlemin sayfasında en yeni, en yavaş ve hatalı istekler listelenir; her biri kendi akışını açar.

- **%95 süresi**, isteklerin %95'inin bundan kısa sürdüğü değerdir. Ortancanın gizlediği yavaş istekler burada görünür. Süreler aralıklara sayılarak tutulduğundan ortanca ve %95 gerçek değerden en çok %20 sapabilir.
- Aynı işlemin istekleri **yol şablonuyla** (`/belge/{id}`) toplanır. Uygulama şablonu bildirmezse İzci adresteki sayıları ve kimlikleri `{id}` yapar. Bir projede en çok 2000 farklı işlem tutulur; fazlası **Diğer işlemler** altında toplanır.

## Ne kadar saklanır

| Veri | Süre | Ayar |
|---|---|---|
| Bütün isteklerin adımları | 2 gün | `TRACE_DAYS` |
| Hata içeren, hatalı ve yavaş isteklerin adımları; kalanların %5'i | 30 gün | `TRACE_KEPT_DAYS`, `TRACE_SAMPLE_PERCENT` |
| İstek listesi (süre, sonuç, müşteri) | 14 gün | `TRACE_REQUEST_DAYS` |
| Saatlik toplamlar (Performans sayfası) | `RETENTION_DAYS` | |
| Uyarı ve üstü loglar | 30 gün | `LOG_DAYS` |
| Daha düşük loglar (proje isterse) | 2 gün; akışı uzun saklanan isteklerinki 30 gün | `TRACE_DAYS`, `LOG_DAYS` |

Hiçbiri `RETENTION_DAYS` değerini ya da organizasyonun ve projenin seçtiği daha kısa süreyi aşmaz. Uzun saklanacak akışlar proje başına dakikada 300 ile sınırlıdır; her isteği yavaş olan bir uygulama veritabanını doldurmasın diye. Hata kaydı olan istekler bu sınıra girmez.

## Proje ayarları

**Projeler › proje › Performans ve loglar:**

| Ayar | Anlamı | Varsayılan |
|---|---|---|
| Performans izleri ve loglar | Kapalıysa gelen adımlar ve loglar atılır; uygulama hata almaz. | Açık |
| Loglar | Kapalıysa yalnız adımlar saklanır. | Açık |
| Yavaş istek eşiği | Bu süreyi bulan istek yavaş sayılır ve akışı uzun saklanır. | 1000 ms |
| En düşük log düzeyi | Bundan düşük loglar atılır. | Uyarı |
| Dakikalık adım ve log satırı | Projenin sınırı; `0` sunucu varsayılanıdır. | 0 |
| İstisnalardan hata kaydı aç | [Yukarıda](#istisnalardan-hata-kaydı) anlatıldı. | Açık |

[Gelen veri filtrelerindeki](filtreler.md) yok sayılan ortamlar ve sürümler burada da geçerlidir.

## Sınırlar

| Sınır | Varsayılan | Aşılınca |
|---|---|---|
| Proje başına dakikada adım | 120.000 (`TRACE_SPANS_PER_MINUTE`) | `429`; SDK yalnız adımları durdurur |
| Proje başına dakikada log satırı | 30.000 (`TRACE_LOGS_PER_MINUTE`) | `429`; SDK yalnız logları durdurur |
| Yazılmayı bekleyen veri | 64 MiB (`TRACE_QUEUE_MB`) | Gönderenden beklemesi istenir; veritabanı yetişemiyor demektir |
| Aylık adım ve log | Sınırsız ([plan](cok-kiracilik.md#planlar-ve-sınırlar)) | Ay sonuna kadar atılır |

Sınıra takılan bir adım ya da log paketi bütün olarak atılır. Bu sırada hatalar gelmeye devam eder. Saklanan ve atılan miktarlar **Organizasyon ayarları › Kullanım** sayfasındadır.

## Kişisel veriler

Adımlar ve loglar saklanmadan önce sunucuda temizlenir:

- **Sorgulardaki değerler** `?` olur: `WHERE tckn = '…'` yerine `WHERE tckn = ?` saklanır. Sorguya ayrıca bağlanan değerler (`db.query.parameter.*`) hiç saklanmaz.
- **İstek ve yanıt gövdeleri** ile yapay zekâ modellerine gönderilen metinler izlerde saklanmaz; yalnız boyutları ve sayıları kalır. Hata olayındaki istek gövdesi ayrıdır, [maskelenerek](guvenlik.md#maskeleme) saklanır.
- **Adresler** adım adında sorgu dizesi olmadan durur; ayrıntılarındaki [hassas alanlar](guvenlik.md#maskeleme) maskelenir, adres içindeki parolalar çıkarılır.
- **Kişiyi tanıtan öznitelikler** (`user.*`, `enduser.*`, istemci IP'si, konum) hiç saklanmaz.
- Diğer öznitelikler ve log metinleri hatalardaki maskeleme kurallarından geçer; projenin **Ek olarak gizlenecek alanlar** ayarı da uygulanır.

Log metnine yazılan bir adı ya da e-postayı İzci tanıyamaz. Bu yüzden loglara kişisel veri yazmayın. Müşteri verisini silme talebi müşterinin isteklerini, adımlarını ve loglarını da siler; bkz. [Kişisel veri talepleri](guvenlik.md#kişisel-veri-talepleri).

## Sorun giderme

**Hatada "İstek akışı" bölümü yok.** SDK'da izleme kapalıdır, örnekleme oranı 1,0'dan küçüktür ya da hata bir istek dışında oluşmuştur. İzi olmayan bir hata için bölüm gösterilmez.

**Akış yarım.** Diğer uygulamanın izlemesi kapalı olabilir ya da aradaki vekil `sentry-trace`, `baggage` ve `traceparent` başlıklarını siliyordur.

**Bazı istekler hiç görünmüyor.** Sentry SDK'larının kendi kuyruğu vardır; istekler çok sık gelirse SDK bir kısmını göndermeden atar ve sayısını bildirir (`izci_sentry_client_discarded_total`, neden `queue_overflow`). .NET'te `MaxQueueItems` değerini yükseltin.

**OpenTelemetry verisi gelmiyor.** `401` anahtarın yanlış, `403` anahtarın olay gönderme kapsamının olmadığı anlamına gelir. Dışa aktarıcı `/v1/traces` yolunu adrese kendisi ekler; `OTEL_EXPORTER_OTLP_ENDPOINT` değerine yol yazmayın.

**Metrikler nerede?** İzci CPU, bellek gibi ölçümleri saklamaz. Dışa aktarıcı hata vermesin diye kabul eder. Kullanmıyorsanız `OTEL_METRICS_EXPORTER=none` ile kapatın.
