# Sistem durumu

Bir uygulama tamamen kapandığında hata gönderemez; İzci'de her şey sakin görünür. **Sistem durumu** bunun içindir: İzci, verdiğiniz adreslere düzenli olarak istek atar, beklediği yanıtı alamazsa kesinti kaydı ve hata kaydı açar, [uyarı kurallarıyla](bildirimler.md#kurallar) haber verir. Adres düzelince kaydı kapatır ve onu da bildirir.

Sayfayı yalnız organizasyonun üyeleri görür. İzci'nin dışarıya açık bir durum sayfası yoktur; adresler, kesintiler ve erişilebilirlik oranları müşterilere gösterilmez.

## Adres ekleme

**Sistem durumu › Adres ekle** (yönetici rolü):

| Ayar | Anlamı | Varsayılan | Sınır |
|---|---|---|---|
| Proje | Kesintinin hata kaydı bu projede açılır. | | |
| Adres | `http://` ya da `https://` ile başlayan adres. Kullanıcı adı ve parola içeremez. | | |
| Sıklık | İki denetim arasındaki süre. | Dakikada bir | 1 dakika – 1 saat |
| Kesinti eşiği | Art arda kaç hata kesinti sayılır. | 3 | 1–10 |
| Beklenen durum kodları | Kodlar ve aralıklar, virgülle: `200-299,401`. | `200-299` | |
| Yöntem | `GET` ya da `HEAD`. `HEAD` sayfayı indirmez; bazı sunucular desteklemez. | `GET` | |
| Sayfada aranacak metin | Yanıtta bulunması gereken metin. Hata sayfasını da `200` ile döndüren uygulamalar için. | (boş) | İlk 2 MiB'ta aranır |
| Zaman sınırı | Yanıtın en geç geleceği süre, saniye. | 10 | 1–30 |
| Ortam | Hata kaydının ortamı. Uyarı kuralları buna göre süzer. | `production` | |

Bir organizasyon en çok 500 adres denetleyebilir. İstekler `izci-uptime/<sürüm>` tarayıcı adıyla gelir; güvenlik duvarınız ya da bot korumanız varsa buna izin verin.

**Hangi adresi denetlemeli?** Ana sayfa yerine uygulamanın bir sağlık adresini (ör. `/health`) verin. İyi bir sağlık adresi veritabanına da bakar ve sorun varsa `503` döndürür. Böylece "sayfa açılıyor ama kimse giriş yapamıyor" durumu da yakalanır.

## Kesinti nasıl anlaşılır

1. Denetim başarısız olursa adres beklenmeden, 20 saniye sonra yeniden denenir. Tek bir ağ takılması kesinti sayılmaz.
2. Art arda **Kesinti eşiği** kadar deneme başarısız olursa kesinti başlar. Başlangıcı ilk başarısız denemedir. Dakikada bir denetlenen bir adresin kesintisi, varsayılan eşikle bir iki dakika içinde anlaşılır.
3. Kesinti sürerken adres, sıklığı ne olursa olsun en az dakikada bir denetlenir.
4. Adres yanıt verince kesinti biter. Bir saat içinde üç kez kapanıp açılan bir adresin kesintisi ancak beş dakika boyunca düzgün yanıt verince biter; böylece art arda "kapandı, açıldı" bildirimi gelmez.

**Kesintinin nedenleri:**

| Neden | Ne demek |
|---|---|
| Alan adı çözümlenemedi | DNS kaydı yok ya da DNS sunucusu yanıt vermiyor. |
| Bağlantı reddedildi | Sunucu açık ama uygulama ya da ters vekil çalışmıyor. |
| Bağlanılamadı, zaman aşımı | Sunucu kapalı, ağ kopuk ya da uygulama yanıt vermiyor. |
| Sertifika sorunu | Süresi dolmuş, başka bir ada ait ya da güvenilir bir kurumca imzalanmamış. Son durumda sunucu çoğu zaman ara sertifikayı göndermiyordur. |
| TLS bağlantısı kurulamadı | Sunucu güvenli bağlantı kuramıyor, ör. yalnız TLS 1.2'den eski sürümleri destekliyor. |
| Beklenmeyen yanıt | Durum kodu beklenenlerden değil, ör. `503`. |
| Metin bulunamadı | Sayfa geldi ama aranan metin yok. |
| Çok fazla yönlendirme | Beşten fazla yönlendirme. |

### Kesinti İzci'den kaynaklanıyorsa

İzci'nin kendi internet bağlantısı koparsa bütün adresler kapalı görünür. Bunu ayırmak için İzci bir adrese bağlanamadığında birkaç **başvuru adresine** de bağlanmayı dener. Onlara da ulaşamıyorsa sonuç "ölçülemiyor" olur: kesinti açılmaz, erişilebilirlik oranı etkilenmez. Başvuru adreslerine yalnız bağlantı açılır, veri gönderilmez. Adresler `UPTIME_REFERENCE_ADDRESSES` ile değiştirilir ([Yapılandırma](yapilandirma.md#sistem-durumu)). İç ağdaki adresler bu sınamaya girmez.

> **İzci'nin sunucusu tamamen kapanırsa kimseye haber veremez.** İzci'yi dışarıdan izleyen en az bir şey olmalı: başka bir sunucudaki basit bir betik ya da bir uptime hizmeti, İzci'nin `/readyz` adresini denetlesin. İzci'yi, izlediği uygulamalarla aynı sunucuda çalıştırmayın.

## Hata kaydı ve bildirimler

Her kesinti, projede bir hata kaydı açar: *"Siteye erişilemiyor: Vatandaş portalı"*. Bir adresin bütün kesintileri aynı kayıtta toplanır; adres yeniden kapandığında kayıt geri döner. Kesinti sürdükçe saatte bir, neden değişirse daha erken yeni bir olay eklenir. Olaylar şu etiketleri taşır:

| Etiket | Değer |
|---|---|
| `uptime.host` | Adresin alan adı |
| `uptime.reason` | `dns`, `refused`, `connect`, `timeout`, `status`, `text`, `redirects`, `protocol`, `tls`, `tls_expired`, `tls_host`, `tls_untrusted`, `blocked`; sertifika uyarısında `certificate` |

Kayıtta adresin sorgu bölümü (`?` sonrası) yer almaz, çünkü orada bir anahtar olabilir.

Ayrı bir uyarı kuralı gerekmez: **Yeni bir hata çıktığında** kuralı ilk kesintiyi de sonrakileri de bildirir. Kuralın proje ve ortam filtresi kesintiye uymalıdır. Adres düzelince, kesintiyi duyuran kanallara *"Site yeniden erişilebilir, kesinti 12 dakika sürdü"* bildirimi gider.

### Sertifika uyarısı

`https` adreslerde İzci sertifikanın bitiş tarihini de izler. 14 gün kala *"Sertifikanın süresi doluyor"* başlıklı ayrı bir hata kaydı açılır ve günde bir yinelenir; kısa ömürlü sertifikalarda uyarı, ömrün son dörtte birinde gelir. Sertifika yenilenince kayıt kendiliğinden çözülür. Otomatik yenileme (ör. certbot) çalışmayı bıraktığında bunu kesintiden önce öğrenmiş olursunuz.

## Bakım

Planlı bir çalışmadan önce adresin sayfasındaki **Bakım** menüsünden süreyi seçin (üye rolü). Bakım sırasında adres denetlenmeye devam eder, ama başarısızlıklar kesinti açmaz, bildirim göndermez ve erişilebilirlik oranını düşürmez. Bakım süresi dolunca kendiliğinden biter; erken biterse **Bakımı bitir** ile kapatın. Adres hâlâ kapalıysa kesinti o zaman başlar.

**Duraklat** denetimi tümüyle durdurur ve siz sürdürene kadar öyle kalır. Kısa çalışmalar için bakımı kullanın: duraklatılan bir denetimi yeniden açmak unutulabilir.

## Geçmiş ve erişilebilirlik

Liste her adres için son 24 saati ve son 30 günün erişilebilirlik oranını gösterir. Adresin sayfasında yanıt süreleri, kesinti listesi ve nedenler vardır.

- **Erişilebilirlik**, ölçülen sürenin kesinti dışında kalan kısmıdır. İzci'nin kapalı olduğu, ölçemediği ve bakımda geçen süreler hesaba katılmaz.
- **Yanıt süresi**, isteğin başından yanıtın ilk baytına kadar geçen süredir; yönlendirmeler dahildir.
- Tek tek denetimler 30 gün (`RETENTION_DAYS` daha kısaysa o kadar), saatlik özetler ve kesintiler 400 gün (`RETENTION_DAYS` daha uzunsa o kadar) saklanır.

## İç ağdaki adresler

Adresleri organizasyon yöneticileri girer. Sunucunun iç ağını taramak için kullanılamasın diye İzci varsayılan olarak yalnız internetteki adresleri denetler; `10.x`, `192.168.x` ve `localhost` gibi adresler kabul edilmez. Denetim bağlantı anında, DNS çözümlemesinden sonra yapılır; alan adını iç adrese yönlendirmek de işe yaramaz.

İç ağdaki uygulamaları denetlemek için sunucu yöneticisi yalnız gereken ağları açar:

```sh
UPTIME_ALLOWED_NETWORKS=10.20.0.0/16,192.168.5.10
```

Bu ağlardaki adresleri bütün organizasyonların yöneticileri denetleyebilir; aralığı dar tutun. Bağlantı-yerel adresler (`169.254.x`, bulut sağlayıcılarının kimlik bilgisi verdiği adresler) hiçbir ayarla açılmaz.

## API

`UptimeService`: `ListUptimeChecks`, `GetUptimeCheck`, `CreateUptimeCheck`, `UpdateUptimeCheck`, `DeleteUptimeCheck`, `SetUptimeMaintenance`, `RunUptimeCheck`, `GetUptimeSeries`, `ListUptimeOutages` ([Yönetim API başvurusu](api/izci.api.v1.md)). Bir dağıtım betiği, `write` kapsamlı bir [erişim anahtarıyla](cok-kiracilik.md#erişim-anahtarları) dağıtımdan önce bakımı başlatıp sonra bitirebilir.

## Sorun giderme

**"Adres özel bir ağda" hatası.** Adres iç ağa çözümleniyor. Yukarıdaki [İç ağdaki adresler](#iç-ağdaki-adresler) bölümüne bakın. Kurum içi DNS, dışarıda da yayımlanan bir adı iç adrese çeviriyor olabilir.

**Site tarayıcıda açılıyor ama İzci erişemiyor.** Nedeni adresin sayfasında yazar. En sık nedenler: bot koruması `izci-uptime` isteklerini engelliyor (`403`), adres oturum istiyor (`401`; kodu beklenenlere ekleyin) ya da sunucu ara sertifikayı göndermiyor (tarayıcılar eksik sertifikayı kendileri tamamlar).

**Kesinti göründü ama bildirim gelmedi.** Uyarı kurallarının ortam filtresine bakın: varsayılan kural yalnız `production` ortamını bildirir, denetimin ortamı farklı olabilir. Hata kaydı yoksayılmışsa da bildirim gitmez.

**Adres "Ölçülemiyor" görünüyor.** İzci'nin sunucusu o sırada internete çıkamıyor. Denetimler HTTP vekili (`HTTPS_PROXY`) kullanmaz, doğrudan bağlanır; sunucunun internete doğrudan çıkışı olmalı. Sunucunun loglarında `uptime: izci's own internet connection changed` satırını arayın.
