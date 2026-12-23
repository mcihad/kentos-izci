# Sentry SDK'larıyla kullanım

İzci, Sentry SDK'larının kullandığı protokolü anlar. Sentry SDK'sı kullanan bir uygulamayı İzci'ye bağlamak için **yalnız DSN'i değiştirmek** yeter; kod değişmez. Sentry olayları İzci olay modeline çevrilir ve gRPC ile gelen olaylarla aynı yoldan geçer: aynı gruplama, uyarılar, müşteri analizi ve yapay zekâ.

Hatalar dışında SDK'ların gönderdikleri de saklanır: **ekler** (ekran görüntüsü, günlük dosyası), **kullanıcı geri bildirimi**, **oturumlar** (sürüm sağlığı), zamanlanmış görevlerin **check-in**'leri ([cron izleme](cron.md)), **performans izleri** ve **loglar** ([izleme](izleme.md)).

## Denenmiş SDK'lar

Uyumluluk, gerçek SDK'ların gönderdiği zarflarla denenir. Bu zarflar depoda test verisi olarak durur ve her değişiklikte yeniden işlenir (`internal/ingest/sentry/testdata/sdk`).

| SDK | Sürüm | Denenenler |
|---|---|---|
| Sentry .NET (konsol, ASP.NET Core) | 6.11.1, 7.0.1 | istisna zinciri, `AggregateException`, `ILogger` hataları, istek bilgisi, ek, geri bildirim, oturum, yakalanmamış çökme, cron kontrolü, işlem ve span'ler, loglar |
| `@sentry/browser` | 11.0.0, 11.29.0 | yakalanan ve yakalanmamış hata, reddedilen promise, geri bildirim, oturum, span, log |
| `@sentry/node` | 10.78.2, 11.0.0, 11.29.0 | hata, ek, geri bildirim, oturum, işlem ve span'ler, log |
| `sentry-python` | 2.70.0, 3.1.0 | hata (kod bağlamı ve yerel değişkenlerle), ek, işlem ve span'ler, log |
| `sentry` (Dart, Flutter'ın temeli) | 9.30.1 | hata, ek, geri bildirim, işlem ve span'ler, log |
| `sentry` (Rust) | 0.49.3 | hata, mesaj, panic |
| `sentry-go` | 0.50.1 | hata, mesaj, panic, işlem ve span'ler, log |

PHP, Ruby, Java/Android ve Apple SDK'ları gerçek SDK ile denenmedi. `sentry-php`'nin kendine özgü biçimleri (dizi olarak gelen başlıklar, boş nesne yerine `[]`, mesajlarda olay düzeyindeki `stacktrace`) elle hazırlanmış örneklerle sınanır.

## DSN

```
https://izk_…@izci.example.com/<proje-numarası>
```

- Kullanıcı adı yerine projenin ingest anahtarı (`izk_…`) yazılır.
- Yol, projenin sayısal numarasıdır (Sentry SDK'ları sayı bekler).

Hazır DSN, **Projeler › proje › Kurulum** sayfasında gösterilir. Numara anahtarın projesine ait değilse İzci `401` döner ve yanıtta DSN'deki proje numarasının uyuşmadığını yazar; DSN'i Kurulum sayfasından yeniden bütün olarak kopyalayın.

## Platformlara göre

**.NET (ASP.NET Core)**

```csharp
builder.WebHost.UseSentry(o =>
{
    o.Dsn = "https://izk_…@izci.example.com/1";
    o.Environment = "production";
    o.Release = "kalem@1.4.2";
    o.SendDefaultPii = true;   // kullanıcı IP'si ve istek başlıkları
    o.TracesSampleRate = 1.0;  // istek akışı ve Performans sayfası
    o.EnableLogs = true;       // ILogger satırları isteğin yanında
});

// İstek boyunca müşteri ve tenant:
SentrySdk.ConfigureScope(s =>
{
    s.SetTag("customer", "sivas-belediyesi");
    s.SetTag("customer_name", "Sivas Belediyesi");
    s.SetTag("tenant", "sivas");
});
```

`ILogger` ile yazılan `Error` ve üstü kayıtlar olay olur; şablon ve parametreleri (`"Ödeme {Provider} tarafından reddedildi"`) ayrı saklanır. .NET yığın izlerinde satır numarası, uygulamayla birlikte dağıtılan PDB dosyalarından okunur (portable PDB, yayın klasöründe varsayılan olarak bulunur).

**Tarayıcı (JavaScript, React)**

```ts
import * as Sentry from "@sentry/browser"; // ya da @sentry/react

Sentry.init({
  dsn: "https://izk_…@izci.example.com/4",
  environment: "production",
  release: "kalem-web@2.3.0",
  integrations: [Sentry.feedbackIntegration()], // isteğe bağlı: geri bildirim düğmesi
});
Sentry.setTag("customer", musteri.kod);
Sentry.setAttribute("customer", musteri.kod); // istek süreleri ve loglar için
```

**Node.js (NestJS, Express)**

```js
const Sentry = require("@sentry/node");
Sentry.init({ dsn: process.env.IZCI_DSN, environment: "production", release: "rapor@2.1.0", tracesSampleRate: 1.0 });
Sentry.setTag("customer", "tokat-belediyesi");
Sentry.setAttribute("customer", "tokat-belediyesi"); // istek süreleri ve loglar için
```

**Python**

```python
import logging, os
import sentry_sdk
from sentry_sdk.integrations.logging import LoggingIntegration

sentry_sdk.init(
    dsn=os.environ["IZCI_DSN"],
    environment="production",
    release="tahsilat@3.0.1",
    traces_sample_rate=1.0,
    integrations=[LoggingIntegration(event_level=logging.ERROR)],
)
sentry_sdk.set_tag("customer", "sivas-belediyesi")
sentry_sdk.set_attribute("customer", "sivas-belediyesi")  # istek süreleri ve loglar için
```

`sentry-sdk` 3 ile `logger.error(…)` kayıtları kendiliğinden hata olmaz ve loglar gönderilmez; ikisini de yukarıdaki `LoggingIntegration` satırı açar. 2.x'te `logger.error(…)` bu satır olmadan da hata olur.

**Flutter**

```dart
await SentryFlutter.init((o) {
  o.dsn = 'https://izk_…@izci.example.com/6';
  o.environment = 'production';
  o.release = 'saha@1.4.2+88';
  o.tracesSampleRate = 1.0;  // istek akışı ve Performans sayfası
  o.attachScreenshot = true; // hata anının ekran görüntüsü, olayın eki olarak
}, appRunner: () => runApp(const App()));
Sentry.configureScope((s) => s.setTag('customer', 'yozgat-belediyesi'));
Sentry.setAttributes({'customer': SentryAttribute.string('yozgat-belediyesi')}); // istek süreleri ve loglar için
```

**Rust**

```rust
let mut options = sentry::ClientOptions::default();
options.release = sentry::release_name!();
options.environment = Some("production".into());
let _guard = sentry::init(("https://izk_…@izci.example.com/7", options));
```

**Go:** `sentry-go` da çalışır, ancak İzci'nin kendi [Go SDK'sı](go-sdk.md) CPU, bellek ve müşteri bilgisini ek ayar gerektirmeden gönderir.

Çalıştırılabilir örnekler: [`examples/sentry/python_sentry.py`](../examples/sentry/python_sentry.py) ve [`examples/sentry/node_sentry.cjs`](../examples/sentry/node_sentry.cjs).

## Müşteri ve tenant

İzci'de müşteri ve tenant ayrı alanlardır; Sentry'de karşılıkları yoktur. İzci bunları şu kaynaklardan okur, bulduğu etiketleri de etiket listesinden çıkarır:

| Sentry'de | İzci'de |
|---|---|
| `customer` ya da `customer_id` etiketi | `customer.id` |
| `customer_name` etiketi | `customer.name` |
| `tenant` ya da `tenant_id` etiketi | `tenant.id` |
| `tenant_name` etiketi | `tenant.name` |
| `izci.` önekli aynı etiketler | aynı alanlar |
| `izci` adlı context (`{"customer": …, "tenant": …}`) | aynı alanlar (etiket yoksa) |

İstek süreleri ve loglarda aynı adlar öznitelik olarak da okunur (`setAttribute`); bkz. [İzleme](izleme.md#sentry-sdksıyla).

## Hangi veri ne olur

| SDK'nın gönderdiği | İzci'de |
|---|---|
| Hata ve mesaj (`event`) | Hata olarak gruplanır; uyarı, müşteri analizi ve yapay zekâ analizine girer. |
| Ek (`attachment`): `AddAttachment`, ekran görüntüsü, görünüm hiyerarşisi | Olay sayfasında **Ekler** bölümü: görseller önizlenir, metinler açılır, diğerleri indirilir. |
| Kullanıcı geri bildirimi (`feedback`; eski SDK'larda `user_report`) | **Geri bildirim** sayfası ve hatanın **Geri bildirim** sekmesi; ilgili olay biliniyorsa hataya bağlanır. |
| Oturum (`session`, sunucu SDK'larında `sessions`) | **Projeler › Sürümler**: çökmesiz oturum ve kullanıcı oranı, oturum sayısı, benimsenme. |
| İstemci raporu (`client_report`) | SDK'nın göndermeden attığı verinin sayısı, [metrik](operasyon.md#metrikler) olarak. |
| Kaynak eşlemesi ve sembol bilgisi (`debug_meta`): debug kimlikli betikler, Flutter uygulama görüntüsü | Yığın izleri yüklenen kaynak eşlemeleri ve sembol dosyalarıyla özgün koda çevrilir; bkz. [Kaynak eşlemeleri ve semboller](kaynak-eslemeleri.md). |
| Cron kontrolü (`check_in`): `CaptureCheckIn`, `withMonitor`, `@monitor` | **Zamanlanmış görevler**: çalışmalar, kaçırılan ve zaman aşımına uğrayan çalışmalar; sorun olunca hata kaydı ve uyarı. Bkz. [Zamanlanmış görev izleme](cron.md). |
| Performans işlemleri ve span'ler (`transaction`, `span`) | Hatanın sayfasında **İstek akışı**, toplu hâlde **Performans** sayfası. Bkz. [İzleme](izleme.md). |
| Loglar (`log`, `otel_log`) | İsteğin akışında, adımların altında. Varsayılan olarak uyarı ve üstü saklanır. |
| Profiller, oturum kayıtları (replay), metrikler | Kabul edilir, saklanmaz. |

Saklanmayan öğeler için SDK hata almaz. Ağ trafiğini azaltmak için bunları SDK'da kapatın (`profilesSampleRate: 0`, `replaysSessionSampleRate: 0` gibi).

### Ekler

- Bir ekin boyutu `INGEST_ATTACHMENT_MAX_BYTES` (varsayılan 10 MiB) ile sınırlıdır; daha büyük dosyalar atılır.
- Ekler olaylarla aynı süre saklanır (`RETENTION_DAYS` ya da organizasyonun, projenin daha kısa saklama süresi).
- Ekran görüntüleri ve dosyalar gizleme kurallarından **geçmez**. Kişisel veri içerebilirler; gerekmiyorsa **Projeler › proje › Gizlilik** sayfasında "Olay eklerini sakla" seçeneğini kapatın.
- Ekler izci arayüzünde oturum açmış organizasyon üyelerine sunulur. HTML, SVG ve betikler tarayıcıda çalıştırılmaz, yalnız indirilir.
- Oran sınırına ya da [gelen veri filtrelerine](filtreler.md) takılan olayların ekleri de atılır.

### Kullanıcı geri bildirimi

Geri bildirim metni olaylardaki gibi maskelenir (kart numarası, TCKN, parola vb.). Ad ve e-posta, kullanıcının kendisinin yazdığı iletişim bilgisidir ve olduğu gibi saklanır. Geri bildirimler projenin oran sınırına sayılır.

### Sürüm sağlığı

Bir oturum; mobil ya da masaüstü uygulamanın bir çalışması, tarayıcıda bir sayfa ziyareti ya da sunucuda bir istektir. İzci her sürüm ve ortam için saatlik olarak başlayan, hata içeren, çöken ve anormal biten oturumları sayar:

- **Çökmesiz oturum:** çökmeyen oturumların oranı. `unhandled` durumu (yakalanmamış ama uygulamayı kapatmayan hata) hata sayılır, çökme sayılmaz.
- **Çökmesiz kullanıcı:** hiç çökme yaşamayan kullanıcıların oranı. Kullanıcı, oturumun `did` değeridir (kullanıcı kimliği ya da kurulum kimliği) ve yalnız anahtarlı özeti saklanır.
- **Benimsenme:** projenin dönem içindeki oturumlarının bu sürümden gelen payı.

`release` değeri olmayan oturumlar sayılmaz. Beş günden eski oturum güncellemeleri atılır. Hiç hata göndermemiş ama oturum bildiren sürümler de listede görünür.

## Eşleme

| Sentry | İzci |
|---|---|
| `exception.values[]` | `exceptions[]` (sıra aynı: kök neden ilk) |
| `stacktrace.frames[]` | `frames[]` (sıra aynı: en eski çağrı ilk) |
| olay düzeyindeki `stacktrace` (`sentry-php`, eski SDK'lar) | tek istisnanın yığın izi; istisna yoksa geçerli iş parçacığının yığını |
| `threads` | `threads`; istisnanın yığın izi yoksa mevcut iş parçacığının yığını gösterilir |
| `breadcrumbs` (dizi ya da `values`) | `breadcrumbs` |
| `message`, `logentry` | `message.formatted`, `message.template`, `message.params`. SDK yalnız şablonu ve parametreleri gönderirse (JavaScript'te `parameterize`) metni İzci oluşturur |
| `request` | `request` (başlıklar sunucuda da maskelenir) |
| `user` | `user`; `ip_address: "{{auto}}"` isteği gönderen adres olur |
| `sdk.settings.infer_ip: "never"` | isteği gönderen adres kullanıcının IP'si olarak saklanmaz; uygulamanın kendisinin yazdığı adres saklanır |
| `contexts.device`, `os`, `runtime`, `browser`, `app`, `gpu`, `culture`, `trace`, `cloud_resource` | aynı adlı İzci bağlamları; İzci'nin ayrı alan olarak tutmadığı bilgiler (ör. .NET'in `device.timezone`) kaybolmaz, ilgili kartta gösterilir |
| .NET `contexts["Current Culture"]` | `culture` |
| `contexts.response` | `response.status_code` |
| diğer `contexts.*` | `contexts.custom` |
| `tags`, `extra`, `sdk`, `modules` | aynı alanlar; `extra`, `contexts` ve iz verilerinde 2⁵³'ten büyük tam sayılar değişmesin diye metin olarak saklanır |
| `fingerprint` | `fingerprint`; `{{ default }}`, `{{ type }}`, `{{ transaction }}` gibi değişkenler [gruplamada](gruplama.md#1-özel-parmak-izi) çözülür |
| `level`: `fatal`/`critical`, `error`, `warning`, `info`/`log`, `debug` | `LEVEL_*` karşılıkları |
| `platform: "other"` ya da `"native"` | SDK adından: Dart, Rust, .NET … |

### Beklenmeyen biçimler

Sentry'nin kendi sunucusu gibi İzci de olayı tek bir hatalı alan yüzünden reddetmez:

- **Alanlar:** Sayı ya da doğru/yanlış değeri metin beklenen yerde metne çevrilir (`release: 12`, `fingerprint: ["sipariş", 5]`). Uymayan değer atılır, olayın kalanı saklanır. Listelerde yalnız bozuk öğe atlanır.
- **Zarf öğeleri:** Okunamayan bir öğe (ör. bozuk bir oturum) atlanır, diğerleri işlenir ve `izci_sentry_items_invalid_total` [metriği](operasyon.md#metrikler) artar. SDK yalnız olayın kendisi ya da zarftaki hiçbir öğe okunamadığında `400` alır.
- **NUL karakterleri** (`\u0000`, ör. PHP'nin anonim sınıf adlarında) metinlerden çıkarılır; PostgreSQL bunları saklayamaz.
- **Performans işlemleri** eski SDK'lardaki gibi `/store/` adresine gelirse zarfla gelenler gibi işlenir.

## Uç noktalar

| Yol | Açıklama |
|---|---|
| `POST /api/{proje}/envelope/` | Güncel SDK'ların kullandığı zarf (envelope) biçimi. |
| `POST /api/{proje}/store/` | Eski SDK'ların tek olay biçimi. |
| `POST /api/{proje}/cron/{izleyici}/{anahtar}/` | SDK'sı olmayan işler için check-in (GET de kabul edilir); bkz. [HTTP ile](cron.md#http-ile). |
| `POST /api/{proje}/integration/otlp/v1/traces`, `…/logs` | SDK'nın OpenTelemetry kipi; bkz. [İzleme](izleme.md#opentelemetry-ile). |
| `/api/0/…` | `sentry-cli` ve derleme eklentilerinin yükleme uçları; bkz. [Kaynak eşlemeleri](kaynak-eslemeleri.md#uç-noktalar). |

Anahtar şu sırayla aranır: `X-Sentry-Auth` başlığındaki `sentry_key`, `Authorization`, `?sentry_key=` sorgu parametresi, zarf başlığındaki `dsn`. Gövde `gzip`, `deflate`, `br` ya da `zstd` ile sıkıştırılabilir; sıkıştırılmış gövde 20 MiB, açılmış hâli 40 MiB ile sınırlıdır. Bir zarf en çok 100 olay taşır.

**Tarayıcılar:** Anahtarın izinli kökenleri boşsa her siteden gelen istek kabul edilir (Sentry'deki gibi). Anahtar zaten sayfa kaynağında göründüğünden bu liste yalnız başka sitelerin tarayıcılarını engeller. Tarayıcı uygulamalarında kendi adreslerinizi yazmanız önerilir (bkz. [Hata gönderme](ingest.md)).

**Cihaz saati:** Zarf, SDK'nın gönderme anını (`sent_at`) taşır. Cihaz saati sunucudan 55 dakikadan fazla sapıyorsa olayın, izlerin ve oturumların zamanları bu farka göre düzeltilir. Yanlış saatli telefonlardan gelen hatalar böylece doğru zamanda görünür.

## Hız sınırı

Sınır aşılırsa İzci `429` ile birlikte Sentry SDK'larının anladığı başlıkları döner: `Retry-After` ve `X-Sentry-Rate-Limits`. Başlık hata ve ek kategorilerini kapsar; SDK'lar bu süre boyunca gönderimi kendiliğinden erteler ve o sırada oluşan olayları atar.

Performans izlerinin ve logların [sınırları ayrıdır](izleme.md#sınırlar). Onlar aşılınca başlık yalnız `transaction`, `span` ya da `log_item` kategorilerini kapsar; hatalar gelmeye devam eder.

Organizasyonun aylık kotası dolduğunda bekleme süresi en çok bir saattir. Yönetici kotayı yükseltirse uygulamalar en geç bir saat içinde yeniden göndermeye başlar; yeniden başlatmak gerekmez. Kayıplar [bildirilir](bildirimler.md#kota-ve-kayıp-uyarıları).

## Sınırlamalar

- **Sembol çözme kısmen var:** JavaScript kaynak eşlemeleri ile Flutter ve Dart sembol dosyaları işlenir ([Kaynak eşlemeleri ve semboller](kaynak-eslemeleri.md)). .NET PDB yüklemeleri (`SentryUploadSymbols`), Android ProGuard/R8 eşlemeleri ve diğer yerel sembol dosyaları işlenmez; PDB'leri uygulamayla dağıtmayan .NET uygulamalarında satır numarası olmaz.
- **Ek uç noktalar yok:** CSP raporları (`/api/{proje}/security/`), minidump (`/api/{proje}/minidump/`) ve Unreal uç noktaları sunulmaz.
- **Eski rapor penceresi yok:** JavaScript SDK'sının `showReportDialog()` penceresi Sentry'nin sunduğu bir sayfayı yükler; İzci'de çalışmaz. Yerine geri bildirim düğmesini (`feedbackIntegration`) ya da `captureFeedback` çağrısını kullanın.
- **Sentry'nin web API'si kısmen var:** Yalnız `sentry-cli`, derleme eklentileri ve `sentry_dart_plugin`'in kaynak eşlemesi, sembol, sürüm ve dağıtım yüklemek için kullandığı uçlar sunulur ([Uç noktalar](kaynak-eslemeleri.md#uç-noktalar)). Hataları ya da olayları okuyan Sentry API'leri yoktur; bunun için İzci'nin kendi API'si ve [MCP sunucusu](mcp.md) vardır.
