# Ghost Tag — Oyun ve Teknik Tasarım Dokümanı

**Sürüm:** v3.1 (kesinleşmiş spesifikasyon; 2026-11-16 uygulama kararları
bölüm 13'te, 2026-11-22 istemci adımının kararları bölüm 14'te, 2026-12-01
açılış ayarı bölüm 15'te, 2026-12-02 ad ve kimlik kararları bölüm 16'da,
2026-12-06 düzeltmenin yeniden oynatılması bölüm 17'de, aynı gün dönüş payı
ve doğrusal dönüş bedeli bölüm 18'de)
**Proje:** GameMesh — Faz 3 demo istemcisi

---

## 0. Özet

Ghost Tag, GameMesh backend'i üzerinde çalışan iki kişilik, asimetrik bir
kovalamaca oyunudur. Dairesel bir arenada bir oyuncu **Avcı**, diğeri
**Kaçak** rolündedir. Avcı kaçağın canlı konumunu görür; kaçak avcıyı
yalnızca 2 saniye geriden gelen sönümlenen ışık izi olarak görür. Maç iki
yarıdan oluşur ve yarı arasında roller değişir.

Tasarımın merkezindeki fikir: **ağ gecikmesi gizlenmez, oyunlaştırılır.**
Ölçülen tek yön gecikmesi ~40 ms iken kaçağın gördüğü iz 2000 ms geriden
gelir; ağ gecikmesi bu tasarımda görünmez hale gelir.

---

## 1. Çekirdek Mekanikler ve Sunucu Doğrulama Modeli

### 1.1 Saat Otoritesi ve Paket Sıralama Kuralı

**Tek zaman otoritesi (`ServerTs`).** Hareket doğrulaması, halka tampon
hizalaması, yakalama penceresi, arena daralması `R(t)` ve beraberlik bozucu
örneklemesi yalnızca paketin sunucuya ulaştığı anki sunucu saatini kullanır.

**İstemci zaman damgası (`cts` / `seq`).** Oyun kurallarında ve sunucu
kararlarında asla kullanılmaz; saldırgan kontrolündedir. Yalnızca iki amaca
hizmet eder:

- Ağda sırası bozulmuş veya yinelenmiş paketleri elemek (`seq <= last_seq`
  ise yoksay)
- İstemci tarafı enterpolasyon tamponunu düzenlemek

### 1.2 Hareket Doğrulaması, Dönüş Ataleti ve Durum Sıfırlama

İstemciden gelen `vx`, `vy` alanları yalnızca diğer istemcilerin
dead-reckoning tahmini için taşınır. **Sunucu yön ve hız hesabını yalnızca
ardışık iki doğrulanmış konumdan türetir.**

#### Başlangıç ve sıfırlama kuralı (`has_prev_motion == false`)

**Yarı başlangıcında** (`COUNTDOWN_1` ve `ROLE_SWAP` sonrası): kaçak arenanın
merkezine `(0, 0)`, avcı `(−450, 0)` noktasına yerleştirilir, her biri
diğerine dönük (bölüm 8 ve 15; 2026-12-01'e kadar noktalar simetrikti:
`(+225, 0)` ve `(−225, 0)`); `θ_{n-1}`, `ServerTs` ve halka
tamponlar temizlenir. Yeni yarının ilk hareket paketinde konum, başlangıç
noktasına göre hız sınırından geçirilir ancak **açısal atalet kontrolü
atlanır** ve ilk yön `θ_0` kaydedilir.

**`DISCONNECT_GRACE` dönüşünde:** oyuncunun kopma anındaki son doğrulanmış
konumu (`P_anchor`) korunur, ancak `ServerTs` ve `θ_{n-1}` sıfırlanır. Dönüş
sonrası ilk paket, 5 saniyelik kopma süresinin `Δt_max` kırpmasına takılıp
oyuncuyu kilitlememesi için yalnızca `P_anchor` üzerinden kurulur.

> **Uygulama notu:** `has_prev_motion == false` durumunda `dt` olarak doğrudan
> `Δt_max` (0,25 sn) kullanmak, yarı başında tek adımda ~90 birimlik sıçramaya
> izin verir. Spawn sonrası ilk pakette tek tick süresi kullanılır:
> `Δt_initial = 0,04 sn`.

#### Ardışık paket doğrulama adımları (`has_prev_motion == true`)

**1 — Zaman adımı sınırlandırma**

```
Δt = clamp(ServerTs_n − ServerTs_{n-1}, 0, Δt_max)     Δt_max = 0,25 sn
```

`Δt` **gerçek geçen süredir**; yalnızca üstten kırpılır ve hem mesafe
bütçesinde (adım 3) hem açısal sınırda (adım 2) aynı değer kullanılır.
`Δt_max` paket birikmesiyle ışınlanmayı önler.

**`Δt` alttan kırpılmaz** (eski `Δt_min` = 0,02 sn tabanı kaldırıldı). Taban,
saniyede 50'den fazla paket gönderen istemciye beklemediği süre için bütçe
yazıyordu: 1 saniyedeki gerçek sürelerin toplamı en fazla 1 saniyedir, ama
tabanla kırpılmış sürelerin toplamı paket sayısıyla büyür. Mesafede bu
60 Hz'de %20 fazla bütçe demekti; dönüşte, ölçülen 1 saniyelik en büyük
kaçak dönüşü:

| Paket hızı | Tabanla | Tabansız | Nominal `ω_max` |
|---|---|---|---|
| 25 Hz | 4,20 rad | 4,20 rad | 4,2 |
| 60 Hz | 5,04 rad | 4,20 rad | 4,2 |
| 120 Hz | 10,08 rad | 4,20 rad | 4,2 |

Taban geri gelmedi. Dönüşün toleransı, mesafedeki slack gibi, **zamanla
dolan ve tavanlı bir paydır** (adım 2; 2026-12-06, bölüm 18): gerçek
sürelerin toplamı sınırlı olduğu için herhangi bir `T` saniyede en fazla
`ω_max · T + P_max` radyan dönülür, paket hızından bağımsız.

**Mikro hareket.** `‖d_ham‖ < ε_hareket` (10⁻³ birim) ise paket "duruyor"
sayılır: konum ve `θ` güncellenmez, yön türetilmez. Milimetre altı bir yer
değiştirmenin açısı gürültüdür; ondan yön türetmek kaçağın `θ`'sını rastgele
savurur ve sonraki gerçek adımda haksız açısal kırpmaya yol açar.

**2 — Yön türetme ve rol bazlı açısal kırpma**

Aday yer değiştirme vektörü ve açısı:

```
d_ham = P_ham − P_{n-1}
θ_ham = atan2(d_ham.y, d_ham.x)
```

**Kaçak (RUNNER)** — açı değişimi, bu adımın süresinin verdiği dönüş ile
önceki adımlardan artan payın toplamıyla kırpılır; dönülen her radyan
mesafe bütçesinden düşer (adım 3):

```
Δθ        = wrapPi(θ_ham − θ_{n-1})
sınır     = ω_max·Δt + pay
Δθ_geçerli = clamp(Δθ, −sınır, +sınır)
pay       = clamp(sınır − |Δθ_geçerli|, 0, P_max)          P_max = 0,25 rad
θ_n       = wrapPi(θ_{n-1} + Δθ_geçerli)
```

**Dönüş payı (2026-12-06, bölüm 18).** İstemci kare başına döner, sunucu
dönüşü paket başına ölçer. 60 Hz çizen bir sayfanın 40 ms'lik paketleri iki
ya da üç kare taşır; üç kare taşıyan paket, 40 ms'nin verdiğinden fazla
dönüş ister. Ağda kümelenen paketlerde de `Δt` küçülür. Pay bu ikisi
içindir ve slack'in açı karşılığıdır: kaçağın hakkı olup kullanmadığı dönüş
birikir (en fazla `P_max`), fazlasını isteyen paket oradan harcar. Paket
başına eklenmez; yalnızca zamanla dolar (düz giden kaçakta ~60 ms'de).
`P_max` bir tick'lik dönüşün (`ω_max · 0,04` = 0,168 rad) bir buçuk katıdır.

**Avcı (HUNTER)** — `ω_max = ∞` kabul edilir, açısal kırpma uygulanmaz
(`θ_n = θ_ham`) ve dönüşün mesafe bedeli yoktur. Ancak durum tutarlılığı
için `θ_{n-1}` yine de güncellenir; rol değişiminde gerekir.

**3 — Mesafe (slack bütçesi) ve daralan arena kırpması**

```
bütçe     = max(0, V · Δt − k · |Δθ_geçerli|)      k = V_kaçak · α · T_tick / π
d_max     = bütçe + slack
d_geçerli = min(‖d_ham‖, d_max)
slack     = clamp(slack + bütçe − d_geçerli, 0, S_max)           S_max = 25 birim
P_n       = P_{n-1} + d_geçerli · (cos θ_n, sin θ_n)
```

`V` rolün hızıdır; avcıda `Δθ_geçerli` terimi yoktur.

**Doğrusal dönüş bedeli (2026-12-06, bölüm 18).** Kaçağın döndüğü her
radyan, kat edebileceği mesafeden `k` birim düşer:
`k = 260 · 0,45 · 0,04 / π` = 1,49 birim/rad. Bedel dönülen açıyla
doğrusaldır, dolayısıyla aynı dönüş kaç pakete ya da kareye bölünürse
bölünsün aynı mesafeye mal olur; en yüksek hızda dönen kaçak her paket
hızında saniyede `260 − k · ω_max` = 253,74 birim gider.

Eski kural hızı çarpanla düşürüyordu
(`V_izin = V_kaçak · (1 − α · |Δθ_geçerli| / π)`): bedel adımın süresiyle de
çarpıldığı için paketin uzunluğuna bağlıydı (40 ms'lik pakette 1,49, 16,7
ms'lik karede 0,62 birim/rad). Sunucu paket başına, istemci kare başına
hesapladığından istemci dönerken kendini sunucunun izin verdiğinden hızlı
sanıyordu. `k`, eski kuralın bir tick'lik pakette verdiği değerdir: tam
tick aralığıyla gelen paketlerde sunucunun mesafe kararı değişmez.

**Slack bütçesi.** Paketler ağda kümelenince ölçülen `Δt` küçülür ve
istemcinin meşru hareketi kırpılır. Tolerans paket başına sabit bir ek
değil, **zamanla biriken ve tavanlı bir bütçedir**: oyuncu izin verilenden
az hareket ettiği her adımda aradaki fark slack'e eklenir (en fazla
`S_max`), izin verilenden fazla hareket ettiğinde slack'ten düşülür. Bu,
hız sınırlayıcıdaki token bucket'ın mesafe cinsinden aynısıdır.

Anahtar özellik: sınır paket başına değil, **toplam mesafe üzerindedir.**
Herhangi bir `T` saniyelik pencerede kat edilebilecek en fazla mesafe
`V · T + S_max` olur ve paket hızından bağımsızdır.

Düzeltmeden sonra aynı ölçüm (dolu slack ile, hareketi kurulmuş istemci;
10, 25, 60 ve 120 Hz'de **aynı**):

| Rol | İlk 1 sn | Sonraki 1 sn | Nominal |
|---|---|---|---|
| Avcı | 250,0 | 225,0 | 225 |
| Kaçak | 285,0 | 260,0 | 260 |

Kaçak/avcı oranı sürekli harekette nominal orandır (260 / 225, +%15,6).

- Dönüş payı aynı kurallara uyar: spawn'da doludur (`P_max`), kopup
  dönmekle yeniden dolmaz, duran oyuncuda tavanına kadar dolar.
- Yarı başlangıcında (spawn) slack doludur (`S_max`).
- `DISCONNECT_GRACE` dönüşünde slack **yeniden doldurulmaz**; kopma anındaki
  değeriyle devam eder. Slack yalnızca zamanla dolar; kopup dönmek bedava
  bütçe vermez.
- Duran oyuncunun slack'i `S_max`'e kadar dolar, orada kalır.

**Neden paket başına sabit değil.** İlk tasarım `d_max = V_izin · Δt +
B_jitter` idi; `B_jitter` (25 birim) her pakete ekleniyordu. Doğrulama hattı
üzerinde ölçüldüğünde (hep uzak bir noktayı isteyen istemci, 1 saniyede kat
edilen mesafe):

| Rol, paket hızı | 1 sn'de | Nominal |
|---|---|---|
| Avcı, 25 Hz | 850,0 | 225 |
| Kaçak, 25 Hz | 885,0 | 260 |
| Avcı, 60 Hz | 1774,5 | 225 |
| Kaçak, 60 Hz | 1817,2 | 260 |

Üç kusur: efektif hız nominalin 3–8 katıydı; sınır paket hızının
fonksiyonuydu; ve iki role aynı sabit eklendiği için kaçak ile avcı
arasındaki hız farkı %15'ten %4'e iniyor, kaçağın avcıdan belirgin hızlı
olmasına dayanan denge ortadan kalkıyordu. 885 birim/sn ile 1000 birimlik
arena çapı 1,1 saniyede geçiliyordu; nominal hızda ~4 saniye sürer.

Sunucu, aktif yarı süresine göre güncel yarıçapı kendisi hesaplar: son 15
saniyede `R_0 → R_min` lineer daralma. `‖P_n‖ > R(t_yarı)` ise konum sınır
çemberi üzerine ölçeklenir.

#### Kısılmalı `clamp` bildirimi

Kırpma sunucu durumunda **her ihlalde anında uygulanır.** Ancak istemciye
geri gönderilen `clamp` uyarısı oyuncu başına en fazla 2–3 mesaj/sn (min
400 ms aralık) ile kısıtlanır. Böylece hile deneyen istemci sınır değerlerini
deneme yanılmayla hızlıca tarayamaz ve sunucu geri bildirim taşmasına
zorlanamaz.

Bildirim, konumun ait olduğu paketin `seq` değerini taşır (2026-12-06,
bölüm 17): istemci düzeltmeyi o paketten sonra yaptıklarıyla birleştirir
(bölüm 3.1). Kısıtlama aynı kalır. `seq`, hangi paketin kırpıldığını açıkça
söyler; taramayı hızlandırmaz, çünkü bildirim sıklığı değişmez ve kırpılmış
konum zaten mesajdaydı.

### 1.3 Halka Tamponu ve Simetrik Yakalama Kontrolü

Sunucu her oyuncu için son 2,5 saniyelik doğrulanmış `(ServerTs, X, Y)`
kayıtlarını sabit boyutlu bir halka tamponda tutar (25 Hz'de ~64 kayıt).
Aynı tampon hem yakalama hizalaması hem botun 2000 ms gecikmeli algısı için
kullanılır.

**Simetrik kontrol kuralı.** HUNTER veya RUNNER fark etmeksizin, hangi
oyuncudan geçerli bir konum paketi gelirse gelsin (`t = ServerTs`), gelen
paketin doğrulanmış konumu **diğer oyuncunun** halka tamponundaki geçmişe
dönük nedensel pencereyle kıyaslanır:

```
t_diğer ∈ [t − 150 ms, t]
```

Bu aralıktaki ardışık örnekler arasında lineer enterpolasyonla en kısa mesafe
`d_min` hesaplanır. `d_min ≤ D_capture` ise yakalama kesinleşir ve yarı
sonlandırılır.

Simetri, yakalama kararının ağda kimin paketinin önce ulaştığına bağlı
olmasını ortadan kaldırır.

> **Uygulama notu:** Pencereye *giren* ilk segment (önceki örnek pencere
> dışında, sonraki içinde) atlanmamalıdır; aksi halde yakalama birkaç
> milisaniye geç tespit edilir.

İleri pencere (`t + 50 ms`) **kullanılmaz**: paket geldiğinde diğer oyuncunun
tamponunda gelecek kayıt bulunmaz.

### 1.4 Sabit Aralıklı Beraberlik Bozucu

İki yarı sonunda yakalama sayıları ve süreleri eşitse, kazananı belirlemek
için **ortalama avcı baskı mesafesi** kullanılır.

Paket hızı farklılıklarının metriği bozmaması için örnekleme gelen paketlerde
değil, **sabit 200 ms'lik sunucu zamanlayıcısıyla** (5 Hz) yapılır. Yalnızca
`HALF_1_ACTIVE` ve `HALF_2_ACTIVE` durumlarında çalışır.

**Mesafe yalnızca o yarıda `HUNTER` rolünde olan oyuncunun baskı toplamına
eklenir.** İki oyuncuya birden eklenirse iki yarının toplamı daima eşit çıkar
ve yakalamasız her maç berabere biter.

İki yarı sonunda ortalama baskı mesafesi daha düşük olan (avcıyken rakibine
daha çok baskı kuran) oyuncu kazanır.

**DRAW kuralı.** Yakalama sayıları, süreleri ve baskı ortalamaları eşit
kalırsa (`|d̄₁ − d̄₂| ≤ 10⁻³`) maç berabere biter. Puanlı maçta her iki oyuncu
+20 puan alır; aktif galibiyet serileri bozulmaz ama artırılmaz.

### 1.5 Bilgi Eşitlikli ve Doğrulamadan Geçen Bot

**Ortak doğrulama hattı.** Botun ürettiği hedef koordinatlar doğrudan oda
durumuna yazılmaz; tıpkı insan istemciler gibi aynı hız, açısal atalet ve
`R(t)` doğrulama hattından geçer. Botun da kendi 2,5 saniyelik halka tamponu
bulunur.

Bu kural iki işe yarar: bot fiziksel kuralları aşamaz, ve her bot maçı
doğrulama hattının canlı testine dönüşür.

**Bot Avcı** (oyuncu kaçak): kaçağın doğrulanmış konumu ve türetilmiş yön
vektörü üzerinden kestirimci ön-kesme uygular; kaçağı `R(t)` sınırına
sıkıştıracak açıdan yaklaşır. Oyuncu botu doğrudan görmediği için mekanik
hareketi fark edilmez.

Bot avcı kaçağı canlı değil, **tepki gecikmesiyle** görür (2026-12-01,
bölüm 15): kararını kaçağın `şimdi − 350 ms` anındaki ya da ondan önceki en
yeni doğrulanmış konumuna ve o örnekle bir öncekinin arasındaki hıza göre
verir. Halka o kadar geriye uzanmıyorken (yarının ilk anları) kaçak
başlangıç noktasında ve hızsız sayılır. Öne nişan alma süresi en fazla
0,5 saniyedir. Gecikme botun engelidir: canlı konuma göre oynadığında her
kaçağı saniyeler içinde yakalıyordu.

**Bot Kaçak** (oyuncu avcı): insan kaçakla **tam bilgi eşitliğine** sahiptir.
Tek girdisi, halka tamponundaki `ServerTs − 2000 ms` anına ait avcı
konumudur. Üzerine 180–260 ms insansı tepki gecikmesi ve arena sınırından
kaçınma sezgisi eklenir. Bot avcının gerçek anlık konumunu bilmediği için
tahmin yürütmek zorunda kalır; yanlış yöne kaçma ve son an manevraları doğal
olarak ortaya çıkar.

> **Uygulama notu:** Botun efektif güncelleme hızı insan oyuncununkiyle
> eşitlenmelidir; aksi halde bot sistematik olarak avantajlı veya dezavantajlı
> olur.

**Bot kaçağın duvar kuralı.** Bot, doğrulama hattının düzelteceği bir hedef
istemez; hat yine de her adımı denetler. Bunun için:

- **Dönüş yarıçapı kadar önce döner.** `turnRadius = V_kaçak / ω_max +
  tampon` (260 / 4,2 + 18 ≈ 79,9 birim; tampon arenanın daralması içindir;
  2026-12-06'ya kadar 15'ti, bölüm 18).
  Bot `R(t) − turnRadius` çizgisini geçtiğinde ve dışa yönelmişse ya da
  dışa kaçmak istiyorsa duvar boyunca, hafif içe dönük (~27°) bir yöne döner.
  Duvar boyunca hangi yöne: zaten gittiği yöne, böylece duvarda hiç tersine
  dönmez (tersine dönüş kaçağı çemberin dışına savurur). Duvara tam karşıdan
  geliyorsa, son gördüğü (`ServerTs − 2000 ms`) avcıdan uzaklaşan yöne.
- **Bir dönüş yarıçapı içeride kademeli.** Bu çizgiden bir `turnRadius`
  daha içeride, kaçış yönünün dışa bileşeni kademeli azaltılır; bot çizgiye
  zaten duvara paralel koşarak varır, çizginin iki yanında zikzak çizmez.
- **Adımını hattın göreceği `Δt` ile planlar.** Sabit tick süresi değil,
  son doğrulanmış adımından bu yana geçen gerçek süre. Erken veya geç gelen
  bir tick botun sınırlarını hattınkiyle aynı biçimde değiştirir.
- **Son çare: adımı kısaltır.** Hedef yine de arena dışına düşecekse adımı
  çembere kadar kısaltır; daha az hareket etmek her zaman meşrudur.
- **Daralan arenayı önceden hesaba katar** (2026-12-01). Bot kaçak yukarıdaki
  kuralları arenanın şimdiki yarıçapına göre değil, `R(t + ileri bakış)`
  yarıçapına göre uygular; ileri bakış bir çeyrek dönüşün süresi artı bir
  tick'tir (`π / (2·ω_max) + tick` ≈ 414 ms), ayrı bir ayar değildir.
  Doğrulama `R(t)` ile yapılmaya devam eder. Gerekçe: merkezden başlayan
  kaçak duvara dik gelir; şimdiki yarıçapa göre planladığında dönüşünü
  bitirmeden arena üzerinden daralıp geçiyordu ve hat onu içeri itiyordu.
  Daralma başlamadan önce `R(t + ileri bakış) = R(t)` olduğu için davranış
  değişmez. İstemcinin kendi paketleri için yaptığının aynısıdır
  (bölüm 3.5).

Kabul ölçütü: iki tam yarılık bot maçında `bot_clamp == 0`; düzenli ve
düzensiz tick'lerle, duran, kovalayan ve duvar boyunca kaçan insanla. Ölçüt
tek bir başlangıç fazıyla değil taramayla sınanır: 160 başlangıç kayması ×
üç tick düzeni (40, 25/55, 10/70 ms) × üç insan davranışı, hepsinde sıfır.
İleri bakış olmadan aynı tarama 25/55 ms düzeninde 160 kaymanın 50'sinde
(duran avcı) ve 10'unda (duvarda dönen avcı) `clamp` veriyordu.

---

## 2. Bağlantı Kopması ve Yeniden Bağlanma

Maç aktifken bir oyuncunun WebSocket bağlantısı koparsa oda
`DISCONNECT_GRACE` durumuna geçer ve 5,0 saniyelik geri sayım başlar.

| Konu | Davranış |
|---|---|
| **Yarı sayacı** | Duraklatılır. `rem_ms` ve `R(t)` daralması dondurulur. Avcı koparsa av süresinden kaybetmez; kaçak son saniyelerde bilerek kopup süreyi eritemez |
| **Yakalama kontrolü** | Duraklatılır. Kopan oyuncu `P_anchor`'da sabit kaldığı için geçici ağ kopması otomatik yakalamaya dönüşmez |
| **200 ms baskı örneklemesi** | Duraklatılır. Baskı mesafesi çarpıtılmaz |
| **Dönüş (RESUME)** | 5,0 sn içinde yeniden bağlanırsa sunucu `snap` gönderir, bölüm 1.2'deki dönüş sıfırlaması uygulanır, yarı kaldığı saniyeden devam eder |
| **Süre dolumu (FORFEIT)** | Kopan oyuncu hükmen yenik sayılır, maç `FINISHED`'a geçer, kalan oyuncu anında yeni eşleşmeye dönebilir |

**Sayaç oyuncu başınadır.** Kopma oda başına değil, oyuncu başına bir
olaydır; her kopan oyuncunun kendi 5,0 saniyelik son tarihi vardır.

| Kural | Davranış |
|---|---|
| Son tarihin başlangıcı | Oda o oyuncuyu beklemeye başladığı an: aktif yarıda veya `DISCONNECT_GRACE` içinde koptuysa kopma anı; geri sayım / rol değişimi sonunda kopuk bulunduysa odanın `DISCONNECT_GRACE`'e girdiği an |
| Bağımsızlık | Bir oyuncunun sayacı diğerininkini etkilemez; ikinci kopan oyuncu kendi tam 5,0 saniyesini alır |
| Oda durumu | Herhangi bir oyuncu kopukken oda `DISCONNECT_GRACE`'te kalır |
| Dönüş | Son tarihinden önce dönen oyuncunun sayacı silinir. Oda, **tüm** oyuncular bağlı olduğunda devam eder |
| Süre dolumu | Oyuncu kendi son tarihi dolunca hükmen yenilir; sonradan dönmesi bunu geri almaz. Rakibi o an bağlıysa maç hemen biter. Rakibi de kopuksa (ve kendi süresi dolmamışsa) oda rakibi beklemeye devam eder: rakip zamanında dönerse hükmen galip gelir |
| İkisinin de süresi dolarsa | Maç geçersiz, puansız, kazanan yok |
| Maç toplamı | Her oyuncunun maç boyunca biriken bekleme süresi tutulur. Tek kopmada en fazla `T_grace` (5 sn), maç toplamında en fazla `T_grace_total` (15 sn): bir kopmanın son tarihi `min(T_grace, T_grace_total − kullanılan)` kadar sonradır. Toplamı tükenmiş oyuncu koptuğu anda hükmen yenilir |

Biriken süre, odanın o oyuncuyu beklediği süredir (son tarihin başladığı
andan dönüşe kadar). Toplam olmadan, dönüp tekrar kopan oyuncu her seferinde
yeni 5 saniye alır ve maçı istediği kadar kilitleyebilirdi.

Oda başına tek sayaç şu hatayı üretiyordu: A `t0`'da, B `t0 + 4,9 sn`'de
kopar, A `t0 + 4,95 sn`'de döner; sayaç `t0 + 5 sn`'de dolar ve B yalnızca
0,1 saniyelik yokluktan sonra hükmen yenilir.

**`COUNTDOWN_1` / `ROLE_SWAP` sırasında kopma.** Geri sayım bittiğinde
oyunculardan birinin bağlantısı kopuksa oda aktif yarıyı **başlatmadan**
doğrudan `DISCONNECT_GRACE` durumuna geçer. Aksi halde yarı, hareket
edemeyen bir oyuncuyla başlar ve grace sayacı hiç tetiklenmez.

**İki oyuncu da koparsa.** İki oyuncunun da kendi son tarihi dolarsa maç
**geçersizdir**: kazanan yoktur, puan yazılmaz, kimseye hükmen
yenilgi işlenmez. `both_disconnected` sayacı artırılır (bölüm 5); bu durum
beklenenden sık görülürse sorun oyuncuda değil bağlantı tarafındadır.

**Sunucu kapanışı.** Sunucu kapanırken (rollout dahil) odalar iptal edilir:
hükmen yenilgi **yazılmaz**, skor katmanına dokunulmaz. Aksi halde her
rollout iki oyuncuyu da "terk etmiş" sayar. Maç ortasındaki oyuncular maçı
kaybeder; bkz. bölüm 11.

**Oda paniği.** Odanın goroutine'i paniklerse panik yakalanır ve loglanır,
maç **geçersiz ve puansız** biter (kazanan yok, skor katmanı çağrılmaz),
süreç ve diğer odalar ayakta kalır. Panikten sonra maçı puanlı bitirmek,
durumu bozuk bir odadan skor yazmak olurdu. `room_panic` sayacı artırılır
(bölüm 5).

**Bağlı sayılma.** Bir oyuncu, odaya katılmış en az bir bağlantısı varken
bağlıdır (ikinci sekme tek bağlantının kopmasını örter).

---

## 3. İstemci Mimarisi, Ekran Yerleşimi ve Kontrol

### 3.1 Kendi karakteri — local prediction

Oyuncu yön girdisini uyguladığı anda istemci karakteri yerel hız formülüyle
**anında** hareket ettirir ve 25 Hz'de (40 ms) tek birleşik paket gönderir.
Sunucu paketleri tek tek onaylamaz; istemci kendi hareketini yalnızca
sunucudan `clamp` geldiğinde düzeltir.

**Düzeltme yeniden oynatılır (2026-12-06, bölüm 17).** `clamp`, sunucunun
belirli bir paketi işledikten sonraki konumudur ve o paketin `seq` değerini
taşır. Mesaj istemciye ulaştığında istemci o paketten bu yana bir
gidiş-dönüş süresi kadar daha hareket etmiştir. İstemci bu yüzden sunucunun
konumuna geçer ve **o paketten sonraki karelerini aynı formülle yeniden
uygular**: karakter, sunucunun bildirdiği yerden bugüne getirilir; bir
gidiş-dönüş önceki yerine geri çekilmez. Çizim, eski yerinden yeni yerine
150 ms içinde kayar.

Bunun için istemci son 1 saniyenin karelerini saklar: girdi, kare süresi, o
karede kullandığı arena yarıçapı ve karenin hangi paketle gideceği. Geçmiş,
yarı başında ve karakterin yeri bir `snap`'ten alındığında boşalır. `seq`
taşımayan bir `clamp` için (eski sunucu) davranış eskisidir: sunucunun
konumuna geçilir, hiçbir şey yeniden oynatılmaz.

Bu, girdi tabanlı reconciliation değildir: sunucu girdi değil konum
doğrular, her paketi onaylamaz ve kendi tarafında geçmişi geri sarmaz
(bölüm 10).

### 3.2 Rakip karakter — remote interpolation

Rakip paketleri istemcide **60 ms'lik render tamponuna** alınır ve son iki
paket arasında lineer enterpolasyonla çizilir. Paket gecikirse son hız
vektörü (`vx`, `vy`) üzerinden en fazla 80 ms dead-reckoning yapılarak donma
gizlenir.

### 3.3 2000 ms ışık izi — nerede uygulanır

**Gecikme sunucuda değil istemcidedir.** Sunucu doğrulanmış `pos` paketlerini
odaya gecikmesiz yayınlar; `RUNNER` rolündeki istemci avcının konumlarını
2,5 saniyelik yerel tamponunda tutar ve ekrana yalnızca **2000 ms öncesine**
ait noktayı, arkasında sönümlenen kuyrukla çizer.

İstemci bu gecikmeyi **kendi yerel alış zamanlarına göre** uygular; sunucu
saatiyle hizalama gerekmez. Paketlerdeki `sts` alanı sıralama ve titreşim
düzeltme için kullanılır, çizim gecikmesinin referansı değildir. Bu, saat
kayması sorununu tamamen ortadan kaldırır.

`HUNTER` rolündeki istemci bu tamponu kullanmaz; kaçağı canlı çizer.

**Yarının ilk 2 saniyesi.** İz tamponu yarı başında avcının başlangıç
noktasıyla doldurulur. Kaçak böylece ilk 2 saniyede boş bir arena yerine
avcının 2 saniye önce gerçekten durduğu yeri görür; iz, avcı hareket ettikten
2 saniye sonra oynamaya başlar. Yarılar dışında (geri sayım, rol değişimi)
kaçağa avcı hiç gösterilmez.

### 3.4 Ekran yerleşimi ve kontrol

**Tek tuval.** Arena tam daire olduğu için ekranın merkezine oturan 1:1
oranlı bir `<canvas>` kullanılır. Üst şeritte `[Rol Rozeti] [00:34] [● ○]`,
alt veya yan panelde canlı skor tablosu özeti.

**Masaüstü:** Fare imleci yön ve hız oranını (%0–100) belirler; tıklama
gerekmez. Alternatif olarak WASD / yön tuşları desteklenir.

**Mobil:** Ekranın herhangi bir yerine parmak basıldığı nokta merkez kabul
edilen **yüzer sanal analog** (floating thumbstick). Sabit ekran butonu
yoktur; tek elle dikey tutuşta başparmakla oynanır.

### 3.5 Teknoloji ve yerel tahminin formülü

**Teknoloji.** Çatısız TypeScript ve Canvas, Vite ile paketlenir. Oyun durumu
`requestAnimationFrame` döngüsünde yaşar, bileşende değil. Arayüz çatısı
veya oyun motoru yoktur; üst şerit ve skor özeti düz DOM'dur. Çalışma
zamanı bağımlılığı yoktur.

**Saat parametredir.** `game/` altındaki modüller (tahmin, enterpolasyon, iz,
arena, durum) saati kendileri okumaz, parametre olarak alır. Sunucudaki
odayla aynı ilke (bölüm 7): testler zamana bağlı olmaz.

**Sabitler gömülmez.** İstemci hiçbir oyun sabitini kodunda taşımaz; hepsi
`snap` mesajının `cfg` alanından gelir (bölüm 6). Tek kaynak sunucudaki
`Config`'tir: oynanış testinde bir sayı değişince yalnızca sunucu yeniden
başlatılır.

**Aynı formül, iki dil.** İstemci kendi hareketini sunucunun doğrulama
hattıyla (bölüm 1.2) aynı formülle hesaplar; yoksa her pakette `clamp` yer.
Bu, formülün Go ve TypeScript'te iki kez yazılması demektir. Ayrışmayı
yakalayan tek şey ortak **altın vektör dosyasıdır**
(`internal/ghosttag/testdata/validate_vectors.json`):

```
girdi:  prev {x, y, theta, slack, turn_slack}, raw {x, y}, dt_ms, role, r
çıktı:  pos {x, y}, theta, slack, turn_slack, clamped
```

Dosya, vektörlerin hesaplandığı sabitleri `snap.cfg` ile aynı biçimde
taşır. Go tarafı referanstır: dosya Go uygulamasından üretilir ve depoya
işlenir; Go testi dosyanın güncel olduğunu, TypeScript testi aynı girdiden
aynı çıktıyı ürettiğini doğrular. Slack ve dönüş payı girdide ve çıktıda
yer alır, çünkü hattın sonucu onlara bağlıdır. Payın tavanı
(`turn_slack_max`) dosyanın sabitleri arasındadır ama `snap.cfg`'de yoktur:
istemci oyunda payı kullanmaz (aşağıda), dolayısıyla onu bilmesi gerekmez
ve alanı tanımayan eski bir sunucuyla da çalışır. Dönüş bedeli `k` ayrı bir
sabit değildir; `v_runner`, `alpha` ve `send_ms`'ten türetilir.

Vektörlerin hepsi önceki paketi olan bir oyuncunun adımıdır. Spawn ya da
dönüş sonrasındaki ilk paket (sunucuda `Δt_initial`, dönüş sınırı yok) bu
biçimde ifade edilemez ve dosyada yoktur; istemci orada sunucudan daha
katı davranır (kendi kare süresiyle ve dönüş sınırıyla hesaplar), bu
yüzden kırpılmaz.

**İstemcide kalan sabitler.** `snap.cfg`'de olmayan ve istemci kodunda duran
sayılar oyun kuralı değildir; sunum ve bağlantı ayarlarıdır:

| Sabit | Değer | Ne için |
|---|---|---|
| `ping` aralığı | 2 sn | RTT ölçümü (bölüm 6'daki 0,5 Hz) |
| Kuyruk `rank` değeri | 1000 | Misafirin eşleştirme sırası; hepsi aynı |
| Erken yenileme | 10 dk | Bölüm 3.6 |
| `1001` sonrası yeniden bağlanma | 0,25–2,25 sn, rastgele | Bölüm 3.6 |
| `clamp` yumuşatması | 150 ms | Düzeltmenin çizimde yayıldığı süre; durum anında düzelir |
| Kare geçmişi | 1 sn | `clamp`'ten sonra yeniden oynatılan kareler (bölüm 3.1). Gidiş-dönüş bundan uzunsa eldeki kadarı oynatılır |
| İz kuyruğu | 500 ms | İzin sönümlenen kısmı (2,5 sn'lik tamponun fazlası) |
| Görsel yarıçap | `d_capture` × 0,4 | Karakterin çizim boyutu |
| Kırpma eşiği | 10⁻⁶ | Sunucudaki kayan nokta eşiğinin aynısı |

**Daralırken ileri bakış.** Arena daralırken istemci karakterini, paketin
yolda geçireceği süre (`send_ms` + RTT/2) sonraki yarıçapın içinde tutar.
Aksi halde paket yoldayken küçülen arena onu sınırın dışında bulur ve her
pakette `clamp` gelirdi.

**Konum tam hassasiyetle gönderilir.** İstemci `x`, `y` değerlerini
yuvarlamaz: 0,01'e yuvarlanan bir konum, arena sınırındaki oyuncuyu sınırın
hemen dışına düşürüp kırpılmasına yol açıyordu. Bir `pos` paketi bu yüzden
bölüm 6'daki ~76 bayt yerine 110–130 bayttır (sınırın %13'ü).

İstemci tahminde slack bütçesini ve dönüş payını **harcamaz** (her adımı
ikisi de 0 iken hesaplar): bütçeler ağ titreşimi ve karelerin paketlere
bölünmesi içindir ve sunucu tarafında birikir; istemci kendi tarafında
harcarsa sunucunun vermediği mesafeyi ya da dönüşü kullanmış olur. Dürüst
bir istemci bu yüzden paydan dolayı daha hızlı dönmez.

### 3.6 Kimlik ve bağlantının sürekliliği

Oyuncu ilk açılışta tek çağrıyla misafir hesabı alır (bölüm 9, Not C) ve
kimliği `localStorage`'da saklanır: oyuncu kimliği, ad, token ve yenileme
sırrı. Gerekçe telemetridir: D1 dönüş metriği ancak oyuncu ertesi gün aynı
`player_id` ile dönerse ölçülebilir (bölüm 5).

Token 2 saat yaşar. İstemci onu **sessizce** yeniler. Yenileme, saklanan
**oyuncu kimliği** ve sırla yapılır, adla değil (2026-12-02, bölüm 16): ad
artık değişebildiği için ada bağlı bir yenileme, adını değiştiren oyuncunun
hesabını kaybetmesi demekti.

| Durum | İstemcinin yaptığı |
|---|---|
| Maç dışında ve token'ın bitmesine 10 dakikadan az kalmış | Sırla yeniler, WebSocket'i yeni token'la yeniden açar |
| REST çağrısı `401` döndü | Sırla yeniler, çağrıyı bir kez tekrarlar |
| WebSocket `1008` ile kapandı (`token expired`, `session revoked`) | Sırla yeniler, yeniden bağlanır, odadaysa yeniden katılır |
| Yenileme `401` döndü (hesap silinmiş ya da süpürülmüş) | Saklanan kimliği atar, yeni misafir hesabı alır |
| WebSocket `1001` ile kapandı (sunucu kapanıyor) | Rastgele gecikmeyle yeniden bağlanır |
| Oyuncu adını değiştirdi | Saklanan adı günceller, sırla yeniler, WebSocket'i yeni token'la yeniden açar |

**Ad token'ın içindedir.** Maçta görünen ad, WebSocket bağlantısının
token'ındaki `username` iddiasından gelir. Ad değişince eski token eski adı
taşımaya devam eder; bu yüzden istemci ad değişikliğinin hemen ardından
token'ını yeniler ve bağlantıyı yeniden açar. Ad yalnızca maç dışında
değiştirilir (bölüm 3.7).

Ad kaydedilip yenileme başarısız olursa (ağ) yeni ad saklanır ve gösterilir,
saklanan kimliğe "token eski adı taşıyor" işareti (`nameStale`) yazılır.
İşaret durdukça kimlik yenilenmesi gereken sayılır: maç dışındaki ilk
fırsatta ve sayfa yeniden yüklendiğinde yenileme denenir; başaran her
yenileme işareti siler. Yenileme o anda da başarısızsa ve token'ın süresi
dolmak üzere değilse oyuncu eski token'la, yani o maçta eski adıyla oynar;
oyundan alıkonmaz. Ad değişikliği, hesabın silindiği ortaya çıkarsa yeni
misafire uygulanmaz: tablonun `401` satırı işler, oyuncu üretilen adıyla
yeni bir misafirdir ve adın kaydedilemediğini okur.

**Her girişte aynı oyuncu.** Aynı tarayıcı profilinden dönen oyuncu aynı
hesabı ve aynı adı bulur: kimlik `localStorage`'da durur, token eskimişse
sırla yenilenir. Hesap, `GUEST_RETENTION` (30 gün) boyunca hiç token almazsa
süpürülür; ondan sonra dönen oyuncu yeni bir misafirdir. Depoyu silen ya da
başka bir tarayıcıya geçen oyuncu da öyle.

**İki sekme, tek kimlik.** Kimlik tarayıcı profilinin deposunda durduğu için
aynı profilin iki sekmesi aynı misafirdir; her biri kendi maçına girer. İki
insanın karşılaşması için iki ayrı profil (ya da bir gizli pencere) gerekir.
Yerel deneme için `?guest=tab` parametresi kimliği o sekmenin
`sessionStorage`'ında tutar; iki sekme o zaman iki misafirdir. Parametre
yokken hiçbir şey değişmez. Çoğaltılan sekme deposunu da kopyaladığı için
aynı misafir olarak kalır.

Oyuncu bunların hiçbirinde bir ekran görmez. Maç ortasında `1008` gelirse
yenileme `T_grace` (5 sn) içinde bitmek zorundadır; maç dışındaki erken
yenileme bunu nadir kılmak içindir.

### 3.7 Durum ekranları

Eşleşme aranıyor, geri sayım, rol değişimi, maç sonu ve "tekrar oyna".
Öğretici yoktur: rol rozeti ve geri sayım ekranındaki tek cümle rolü anlatır.
Kabul ölçütü: projeyi hiç bilmeyen biri bağlantıya tıklayıp 60 saniye içinde
kurulum, kayıt veya açıklama olmadan oynayabilmelidir.

Akış: WebSocket açılır → `POST /queue` (`mode: ghosttag`) → `MatchFound`
→ `join` → `snap`. Maç sonunda "tekrar oyna" aynı akışı kuyruktan başlatır.

**Oyuncu adını görür ve isterse değiştirir (2026-12-02).** Ad üst şeritte
ve "eşleşme aranıyor" ekranında yazar; bot maçında da. Arenada karakterin
altındaki etiket "you" olarak kalır: orada soru "hangisi benim"dir, "adım
ne" değil. Adın yanındaki küçük düzenleme düğmesi yalnızca "eşleşme
aranıyor" ekranında vardır.

İstemcide (2026-12-06): üst şeritte ad yalnızca yazıdır. Arama ekranının
kutusunda "Playing as <ad>" satırı ve yanında düzenleme düğmesi durur; satır
yerinde alana dönüşür, Enter kaydeder, Escape vazgeçer. Düzenleme açıkken
oyun klavyeyi, fareyi ve dokunuşu bırakır.

Maç sonu ekranında ad satırı yoktur (2026-12-07). İlk sürümde orada da
duruyordu; oynayınca her maçın sonunda "Play again"in üstünde çıkan satır
kalabalık göründü ve kaldırıldı. Ad o ekranda yalnızca üst şeritte yazar;
adını değiştirmek isteyen bunu arama ekranında yapar.

- **Yolu uzatmaz.** Zorunlu alan, maç öncesi form ya da onay adımı yoktur.
  Hiçbir şeye dokunmayan oyuncu üretilen adla, bugünkü sürede oynar.
- **Arama ekranında düzenleme kuyruğu bekletir.** Düzenleme açılınca
  istemci kuyruktan çıkar; kaydedince ya da vazgeçince yeniden girer. Sebep:
  ad değişikliği token yenilemesi ve yeni bir WebSocket ister, `MatchFound`
  ise en-fazla-bir-kez iletilir (bölüm 11); kuyruktayken yeniden bağlanan
  istemci eşleşmesini kaçırabilirdi. Eşleşme düzenleme açılmadan hemen önce
  bulunmuşsa maç başlar ve düzenleme kapanır. Ad isteği, kuyruktan çıkış
  kesinleşmeden gönderilmez: `DELETE /queue` `200` döndüyse hemen; `404`
  döndüyse (bilet zaten yoktu, eşleşmiş olabilir) yoldaki bir `MatchFound`
  için 1,5 saniye beklendikten sonra. Cevapsız kalan `DELETE` yeniden
  denenir. Reddedilen bir addan sonra alan açık kalır ve arama, oyuncu
  kaydedene ya da vazgeçene kadar bekler.
- **Maç bitince odadan çıkılır.** Soket her yeni bağlantıda odasına yeniden
  katılır; bitmiş odaya katılım `JoinRejected` alır ve istemci bunu "oda
  gitti, yeniden ara" diye okur. İstemci bu yüzden `match_end` gelir gelmez
  odayı bırakır: maç sonu ekranında bağlantı hangi nedenle yenilenirse
  yenilensin (kopma, sunucunun yeniden başlaması, erken yenileme), oyuncu
  "Play again"e basmadan aramaya ya da maça girmez. Odadan çıkıldığı için
  maç sonu ekranında ping de gönderilmez.
- **Reddedilen ad yerinde söylenir.** Kurala uymayan, alınmış ya da izin
  verilmeyen ad ve saatlik sınırın dolması, alanın altında tek cümleyle
  yazılır; oyuncu eski adıyla oynamaya devam eder. Kurallar bölüm 9,
  Not C'dedir.

**Yarı başında tek işaret.** Kaçak ilk 2 saniyede hareket eden bir şey
görmez (bölüm 3.3) ve yerinde durursa o sürede yakalanır (bölüm 11). Geri
sayım cümlesi bunu söyler ve yarı başlarken kaçağa `trail_ms` boyunca kısa
bir "RUN!" işareti, avcıya kısa bir "CATCH!" işareti gösterilir. Öğretici
değildir; tek işarettir.

**Maç sonu nedenini söyler.** `match_end` kimin kazandığını taşır, nedenini
taşımaz. İstemci nedeni iki `half_end` mesajından çıkarır ve sonucun altında
tek cümleyle yazar; sıra sunucudaki karar sırasıdır (bölüm 1.4):

| Durum | Cümlenin söylediği |
|---|---|
| Yalnızca bir yarıda yakalama | Yakalayan kazandı, süresiyle |
| İki yarıda da yakalama, süreler farklı | Hızlı olan kazandı, iki süreyle |
| Yakalama yok, ya da süreler eşit | Baskıya kaldı: avcıyken avına daha yakın duran kazandı |
| İkiden az yarı oynandı | Rakip ayrıldı (hükmen) |
| Beraberlik | Ne yakalama ne baskı ayırdı |
| Kazanan yok, beraberlik değil | Maç iptal edildi, sayılmaz |

Baskının sayısal değeri istemciye gönderilmez; baskıyla biten maç adıyla
söylenir, ölçüyle değil.

**Roller şekille de ayrılır.** Avcı turuncu baklava, kaçak mavi dairedir:
arenada, üst şeritteki rozette ve ekran başlıklarında. Renk tek ayırıcı
değildir. Kaçağın gördüğü iz içi boş, kesik çizgili bir baklavadır ve
"2 s ago" etiketini taşır (değer `trail_ms`'den gelir). Görsel efektler
gerçek konumların üstüne biner; karakter konumları, tahmin, enterpolasyon ve
izin yaptığından öte yumuşatılmaz. `prefers-reduced-motion` gözetilir.

### 3.8 Geliştirici modu

`?debug=1` ile açılan gizli katman: RTT, gelen ve giden paket hızı, `clamp`
sayısı, enterpolasyon tamponunun durumu, o anki `R(t)`. Oynanış ayarı bu
olmadan yapılamaz. Tarayıcı gecikme ölçümünün zaman damgaları da yalnızca bu
modda dışarı verilir (bölüm 9, Not B).

---

## 4. Skor Tablosu ve Suistimal Korumaları

**Redis anahtarları**

- `lb:ghosttag:alltime` — genel sıralama
- `lb:ghosttag:daily:YYYY-MM-DD` — günlük sıralama (UTC gün anahtarı, geri
  dönüş kancası)
- `player:stats:{player_id}` (HASH) — takma ad, toplam galibiyet, aktif seri,
  en hızlı yakalama

**Puan değişimi (yalnızca insan-insan maçlarda)**

| Sonuç | Δ Puan |
|---|---|
| Galibiyet (yakalama ile) | `40 + HızBonusu + SeriBonusu` |
| Galibiyet (beraberlik bozucu ile) | `40 + SeriBonusu` (HızBonusu = 0) |
| Mağlubiyet (tamamlanan maç) | +5 (katılım) |
| Berabere | Her iki oyuncuya +20, seriler korunur (artırılmaz) |
| Hükmen terk | Terk eden −25 ve serisi **sıfırlanır**; kalan +40 (HızBonusu = 0, SeriBonusu = 0), serisi korunur ama **artırılmaz** |

**Seri bonusu:**

```
SeriBonusu = min(win_streak × 5, 25)
```

`win_streak`, **bu galibiyet dahil edilmiş** değerdir: ekranda gösterilen seri
ile ödüllendirilen seri aynıdır. İlk galibiyet +5, tavan 5 maçlık seride +25.
Mağlubiyet seriyi sıfırlar; beraberlik ve hükmen kazanılan maç seriyi ne
bozar ne artırır.

**Hız bonusunun kaynağı:** kazananın **kendi avcı yarısındaki** yakalama
süresi (`dur_ms`). Kazanan beraberlik bozucuyla belirlendiyse 0'dır.

**Hız bonusu — birim milisaniye:**

```
HızBonusu = floor( max(0, T_yarı_ms − dur_ms) / 1000 )
T_yarı_ms = 45000 ms,  maksimum +45 puan
```

**Suistimal korumaları**

- **Bot maçları hariç** (`is_bot_match == true`): puan üretmez, Redis'e
  yazılmaz.
- **Aynı çift koruması:** aynı iki `player_id` arasında aynı UTC günü içinde
  oynanan tekrar maçlar puan üretmez. İki hesabın anlaşarak sırayla terk edip
  net puan kasmasını engeller.

**Skor yazım yolu.** WebSocket servisi maç sonucunu doğrudan Redis'e yazar;
anahtarları ve işlemi `internal/leaderboard` sahiplenir, oyun paketi yalnızca
bir arayüz görür. Gerekçe: `match_end.deltas` seri bonusunu içerir, yani maç
bitiminde seri durumu **senkron** okunmak zorundadır.

- Tek atomik işlem: aynı-çift-gün anahtarı, **oda kimliğiyle idempotans
  anahtarı**, seri okuma, iki sıralama ve `player:stats` yazımı. Aynı odanın
  yeniden denenmesi çift puan yazmaz, ilk sonucun aynısını döndürür.
- Yazma başarısız olursa `match_end` `ranked: false` ve sıfır `deltas` ile
  gider; hata sayılır ve sonuç loglanır. Oyuncuya yazılmamış puan gösterilmez.
- Başarılı yazımdan sonra, puanı değişen her oyuncu için mevcut yayıncıyla
  `LeaderboardUpdated` yayınlanır; aksi halde diğer istemcilerin skor tablosu
  bayat kalır. Bu olayın artık iki üreticisi vardır, bkz. bölüm 11.

**Uygulama (`internal/leaderboard/ghosttag.go`).**

| Anahtar | Tür | Ömür | İçerik |
|---|---|---|---|
| `lb:ghosttag:alltime` | ZSET | kalıcı | Genel Ghost Tag sıralaması |
| `lb:ghosttag:daily:YYYY-MM-DD` | ZSET | 8 gün | O UTC gününün sıralaması |
| `player:stats:{player_id}` | HASH | kalıcı | `wins`, `win_streak`, `fastest_capture_ms` |
| `ghosttag:settled:{room}` | STRING (JSON) | 7 gün | Odanın yerleşim sonucu; aynı odanın yeniden denenmesine aynı cevap |
| `ghosttag:pair:{gün}:{a}:{b}` | STRING | 48 saat | İki oyuncu o gün puanlı bir maç yerleştirdi (oyuncular sıralı, sıra fark etmez) |

- **İyimser işlem.** Tek `WATCH/MULTI/EXEC`: oda kaydı, çift anahtarı ve iki
  oyuncunun `player:stats`'ı izlenir. Seri, puanı yazan işlemin içinde okunur;
  aynı oyuncunun aynı anda biten iki maçı aynı seriye bina edemez.
- **Çakışmada yeniden deneme.** İzlenen anahtar değişmişse işlem en fazla 5
  kez yeniden denenir. Puan kuralı saf olduğu için her denemede yeniden
  çağrılabilir.
- **Puansız cevap da hatırlanır.** Aynı çiftin aynı gündeki ikinci maçı hiçbir
  şey yazmaz ama oda kaydına "puansız" yazılır; çift anahtarının süresi dolsa
  bile o odanın tekrar denenmesi puanlı olmaz.
- **Olay hangi tabloya ait.** `LeaderboardUpdated` olayına isteğe bağlı
  `board` alanı eklendi: Ghost Tag olayları `"board":"ghosttag"` taşır ve
  sıra/puan Ghost Tag genel tablosundandır. Alan yoksa olay eskisi gibi
  leaderboard servisinin genel tablosunu anlatır. Olaylar oda cevabını
  beklemez; `match_end`'i geciktirmezler.
- **Takma ad sunucu çekirdeği adımında yazılmıyordu** (maçı yerleştiren
  WebSocket servisi oyuncuyu yalnızca `player_id` ile tanıyordu). İstemci
  adımında eklendi; aşağıdaki "Takma ad yazılır" paragrafına bakınız.
- **Redis Cluster ile uyumsuz.** İşlem farklı slotlara düşen anahtarları
  birlikte izler; tek düğümlü Redis'te (bugünkü kurulum) çalışır, Cluster'a
  geçişte anahtarlara ortak hash tag gerekir.

**Hesap yükseltme uyumu.** Skorlar `player_id` (JWT `sub`) anahtarına
yazıldığı için misafir oturumu ileride kalıcı hesaba bağlandığında puan ve
seri kayıpsız devreder. Misafirler puan yazar ve tabloda görünür.

**Takma ad yazılır (2026-11-22).** Maç sonucu yazılırken oyuncunun adı
`player:stats`'ın `name` alanına işlenir. Ad, WebSocket bağlantısının
JWT'sindeki `username` iddiasından gelir; oyun paketi adı yalnızca taşır.

**Ad değişince tablo da değişir (2026-12-02).** Tablo adı `player:stats`'tan
okur; oraya ad yalnızca maç sonucu yazılırken girdiği için bir ad
değişikliği tabloya kendiliğinden ulaşmazdı. Player servisi her profil
değişikliğinde outbox'a `PlayerUpdated` yazar; leaderboard servisinin oyuncu
olaylarını dinleyen tüketicisi (bugüne kadar yalnızca `PlayerDeleted`'i
işliyordu) bu olayda `name` alanını günceller. **Yalnızca kayıt zaten
varsa:** hiç puanlı maç oynamamış oyuncu için `player:stats` yaratılmaz.
Varlık kontrolü ve yazma tek atomik adımdır; aksi halde araya giren bir
hesap silme, silinmiş oyuncuya yalnızca addan oluşan bir kayıt bırakırdı.

**Okuma uç noktası.** `GET /api/v1/leaderboard/ghosttag` (herkese açık),
`board=daily|alltime` (varsayılan `alltime`) ve `limit` (varsayılan 10, en
fazla 50) ile. Adı hiç yazılmamış oyuncu `Player` olarak görünür. Her satır **yalnızca ad, puan ve
sıra** taşır: oyuncu kimliği, e-posta ve tarih dönmez. Tablodaki ad artık
bir insanın yazdığı bir ad olabilir (misafir de adını değiştirebilir,
bölüm 9 Not C); oyuncunun seçtiği ad tabloya girdiğinde herkese açık olur.
Bu bilinçli bir sonuçtur ve ad denetiminin sınırları bölüm 11'dedir.

**Hesap silinince** oyuncunun tablo kayıtları ve `player:stats` anahtarı da
silinir (bölüm 9, Not C).

---

## 5. Telemetri ve Başarı Metrikleri

| Metrik | Tanım | Hedef |
|---|---|---|
| Tur tamamlama oranı | Başlayan maçların `FINISHED`'a ulaşma yüzdesi | > %85 |
| İkinci tur oranı | Maçı bitirenlerin 30 sn içinde ikinci maça başlama oranı | — |
| D1 dönüş | Aynı `player_id` ile ertesi gün tekrar oynama oranı | — |
| `ranked_match_ratio` | Puanlı maç / toplam maç | — |
| Bot/insan maç oranı | — | — |
| `clamp` tetiklenme sıklığı | Doğrulama hattının kırpma sayısı | — |
| Maç sonu RTT dağılımı | — | — |
| `join_timeout` | `T_join` içinde odaya katılmayan oyuncu yüzünden iptal edilen maç sayısı | — |
| `both_disconnected` | İki oyuncunun da kopmasıyla geçersiz sayılan maç sayısı | — |
| `room_panic` | Paniklediği için geçersiz bitirilen oda sayısı | 0 |
| İlk yarı avcısının kazanma oranı | İki yarısı da oynanarak sonuçlanan insan-insan maçlarda `first_hunter_won / (first_hunter_won + second_hunter_won)` | ~%50 |

**İlk yarı avcısı oranı neden ölçülür:** rol sırası teoride küçük bir
asimetri taşır; ikinci yarının avcısı geçmesi gereken süreyi bilir. Oran
%50'den belirgin saparsa rol sırası avantaj yaratıyor demektir.

Sayaçlar `gamemesh_ws_game_events_total{event="…"}` serisinde tutulur; oda
veya oyuncu etiketi taşımaz.

**Oranların sayaçlardan hesabı (2026-11-22).** Bot hiçbir oyuncu sayacına
girmez; bot maçındaki insan girer.

| Oran | Hesap | Sayaçların tanımı |
|---|---|---|
| Tur tamamlama | `match_completed / match_started` | Başlangıç: oda `WAITING`'den çıkar. Tamamlanma: maç iki yarısı oynanarak biter. Hükmen biten ve geçersiz sayılan maç tamamlanmış **sayılmaz** |
| `ranked_match_ratio` | `ranked / (match_completed + forfeit)` | `ranked`: puan yazılan maç. Hükmen biten maç da puan yazar, bu yüzden payda sonuçlanan bütün maçlardır |
| İkinci tur | `second_round / player_finished` | `player_finished`: tamamlanan maçın her insan oyuncusu için +1. `second_round`: o oyuncunun yeni maçı 30 sn içinde başlarsa +1 |
| D1 dönüş | bugünün `d1_return` artışı / dünün `player_day` artışı | `player_day`: oyuncunun o UTC günündeki ilk maç başlangıcı. `d1_return`: aynı anda bir önceki UTC gününde de maç başlatmışsa |

Oyuncu bazlı iki oran, etiket yerine kısa ömürlü Redis işaretleriyle
tutulur: `ghosttag:finished:{player_id}` (30 sn; yeni maç başlarken okunup
silinir) ve `ghosttag:active:{YYYY-MM-DD}` (küme, 3 gün). İşaretler
telemetridir: yazılamazlarsa maç etkilenmez, sayaç o olay için artmaz.

D1'in sınırı: kimlik tarayıcının deposunda durur. Depoyu temizleyen, başka
tarayıcıdan ya da gizli sekmeden gelen oyuncu yeni oyuncu sayılır; ölçülen
D1 gerçeğin **alt sınırıdır**.

**İkinci tur oranı belirleyici metriktir:** "biri bu oyunu ikinci kez oynar
mı?" sorusunun doğrudan ölçümü ve projenin gerçek oyuna dönüşüp
dönüşmeyeceği kararının dayanağı.

---

## 6. Mesaj Sözleşmesi

GameMesh sınırları: oyuncu başına **60 mesaj/sn** (patlama 120), mesaj başına
en fazla **1024 bayt**.

| Tip | Yön | Sıklık | Örnek yük | Boyut |
|---|---|---|---|---|
| `pos` (gelen) | Client → Room | 25 Hz (40 ms) | `{"t":"pos","seq":142,"cts":173168,"x":120.4,"y":-45.2,"vx":180,"vy":-90}` | ~76 B |
| `pos` (yayın) | Server → Room | 25 Hz (40 ms) | `{"t":"pos","from":"p_9f2a","sts":173168040,"x":120.4,"y":-45.2,"vx":180,"vy":-90}` | ~84 B |
| `ping` / `pong` | Client ↔ Server | 0,5 Hz | `{"t":"ping","cts":173168}` | ~28 B |
| `snap` | Server → Room | Olay bazlı | `{"t":"snap","state":"HALF_1_ACTIVE","sts":173168000,"rem_ms":45000,"r":500,"players":[{"id":"p_9f2a","name":"SwiftFox4821","role":"HUNTER","x":-450,"y":0,"theta":0,"connected":true}, …],"cfg":{…}}` | ~600 B |
| `clamp` | Server → tek istemci | İhlalde, max 2,5 Hz | `{"t":"clamp","seq":142,"x":118.0,"y":-44.0,"theta":1.52}` | ~56 B |
| `half_end` | Server → Room | 2 kez/maç | `{"t":"half_end","half":1,"reason":"CAPTURE","dur_ms":28400,"hunter":"p_9f2a","runner":"p_1b3c"}` | ~145 B |
| `match_end` | Server → Room | 1 kez/maç | `{"t":"match_end","winner":"p_9f2a","is_draw":false,"ranked":true,"deltas":{"p_9f2a":61,"p_1b3c":5}}` | ~165 B |

**Zarf.** Tablodaki yükler GameMesh zarfının `data` alanında taşınır; boyut
sütunu yalnızca yükü sayar, zarf ~40 bayt ekler (en büyük paket sınırın
%64'ünde olduğu için sorun değil).

- Gelen: `{"action":"relay","room":"<id>","data":<yük>}`. Mevcut relay boyut,
  hız ve üyelik kontrolleri önce çalışır. Validated odada `data` açılır ve
  odanın olay döngüsüne verilir; opaque yayın **yapılmaz**, tanınmayan `t`
  reddedilir.
- Giden: `{"type":"Game","room":"<id>","data":<yük>}`. `Relay` tipi "eşten
  gelen, yorumlanmamış bayt" demektir; `Game` tipi sunucu kararıdır. Ayrım
  kablo üzerinde görünür kalır.

**`snap.cfg` — oyun sabitleri (2026-11-22).** Her `snap`, istemcinin
ihtiyaç duyduğu sabitleri sunucunun `Config`'inden taşır; istemci kodunda
sabit yoktur (bölüm 3.5).

```
"cfg":{"v_runner":260,"v_hunter":225,"omega_max":4.2,"alpha":0.45,
       "r0":500,"r_min":280,"d_capture":36,"slack_max":25,"move_eps":0.001,
       "dt_max_ms":250,"t_half_ms":45000,"t_shrink_ms":15000,"send_ms":40,
       "trail_ms":2000,"interp_ms":60,"dr_ms":80}
```

| Alan | Kullanan |
|---|---|
| `v_runner`, `v_hunter`, `omega_max`, `alpha`, `slack_max`, `move_eps`, `dt_max_ms` | Yerel tahmin: doğrulama hattının formülü (bölüm 1.2) |
| `r0`, `r_min`, `t_half_ms`, `t_shrink_ms` | `R(t)`: `snap` olay bazlı olduğu için daralma sırasında yarıçapı istemci hesaplar |
| `d_capture` | Yakalama yarıçapının çizimi |
| `send_ms` | Konum gönderim aralığı. Odanın tick'idir (`Tick`, 40 ms): botun paket aralığı ile insanınki aynı olmalıdır (bölüm 1.5) |
| `trail_ms`, `interp_ms`, `dr_ms` | Işık izi gecikmesi, enterpolasyon tamponu, dead-reckoning tavanı (bölüm 3) |

`players[].name` oyuncunun adıdır; üst şerit ve maç sonu ekranı için. Botun
adı sabittir (`Bot`). Oda bir oyuncunun adını bağlantısından öğrenir;
öğrenene kadar alan boş dizedir.

**`snap` boyutu (ölçülen).** İki 36 karakterlik kimlikle 571 B; iki adın
her biri en uzun kullanıcı adı (32 karakter) olduğunda 655 B. Bir test
`snap`'in 1024 baytın altında kaldığını doğrular ve boyutu yazar. 1024
bayt gelen mesajların sınırıdır; giden `snap` için bir sınır uygulanmaz,
test dokümandaki hedefi korur. `snap` olay bazlı olduğu için (maç başına
bir düzine civarı) bant genişliğine etkisi yoktur.

**`sts` birimi:** oda başlangıcından itibaren milisaniye (monoton). İstemci
çizim gecikmesini yerel alış zamanından uyguladığı için (bölüm 3.3) `sts`
yalnızca sıralama ve titreşim düzeltme içindir; duvar saati taşımaz.

**`match_end` örneği:** `40 + floor((45000 − 28400) / 1000) + 5 = 61`
(yakalama 28,4 sn'de, seri = 1).

**Yayın yönündeki `pos` paketinde** `seq` ve `cts` temizlenir; `from` alanı
sunucu tarafından JWT kimliğinden yazılır, `sts` sunucu alım zamanıdır.
İstemci iddiası hiçbir alanda taşınmaz — `vx`/`vy` yalnızca dead-reckoning
ipucudur.

**`clamp.seq` (2026-12-06).** `x`, `y`, `theta` sunucunun bu `seq`'li `pos`
paketini işledikten sonraki durumudur; istemci o paketten sonraki karelerini
bu konumun üstüne yeniden uygular (bölüm 3.1). Paketsiz bir düzeltmede
(paketi kesilmiş oyuncuyu daralan arenanın içine alan kural, bölüm 1.2)
alan, o oyuncudan en son kabul edilen paketin `seq`'idir; henüz kabul
edilmiş paket yoksa alan mesajda yer almaz. Alanın eklenmesi iki yönde de
uyumludur: alanı tanımayan istemci onu okumaz ve eskisi gibi davranır;
alanı bulamayan istemci (eski sunucu) hiçbir şeyi yeniden oynatmaz.

**`match_end` beraberlikte:** `winner` boş dize, `is_draw: true`.
Puansız maçta (`ranked: false`) `deltas` tüm oyuncular için 0'dır.

**Sınır sağlaması:** istemci çıkışı 25 + 0,5 = **25,5 msg/sn** (sınırın
%42,5'i); sunucu yayını en fazla 27,5 msg/sn; en büyük paket `snap`,
en fazla 655 bayt (1024 baytın %64'ü).

---

## 7. Oda Durum Makinesi

```
[Matchmaking Tick (5s): 2 İnsan veya 1 İnsan + Bot]
                       │
                       ▼
              ┌─────────────────┐   [T_join (10 sn) doldu]
              │     WAITING     │ ─────────────────────────► İPTAL
              │ • İnsan oyuncular│   (puansız, hükmen yenilgi yok,
              │   odaya katılır │    join_timeout sayacı)
              └────────┬────────┘
                       │ [tüm insan oyuncular katıldı]
                       ▼
              ┌─────────────────┐
              │   COUNTDOWN_1   │ (2.0 sn — spawn noktaları + roller)
              └────────┬────────┘
                       ▼
┌──────────────────────────────────────────────────────────┐
│                      HALF_1_ACTIVE                       │
│ • Max süre: T_half_ms (45000 ms)                         │
│ • Son 15000 ms: R(t) daralır (R_0 → R_min)               │
│ • Her 200 ms: sabit aralıklı baskı mesafesi örneklenir   │
└─────────┬────────────────────────────────────┬───────────┘
          │                                    │
 [Bağlantı koptu]                 [Simetrik yakalama VEYA süre doldu]
          │                                    │
          ▼                                    ▼
┌────────────────────┐              ┌────────────────────┐
│ DISCONNECT_GRACE   │              │     ROLE_SWAP      │ (3.0 sn)
│ • Max 5.0 sn       │              │ • Durumlar sıfırla │
│ • Sayaç DURAKLAR   │              │ • Spawn'a yerleştir│
│ • Yakalama DURAKLAR│              │ • Tamponları sil   │
│ • Örnekleme DURAKLAR│             └─────────┬──────────┘
└───┬────────────┬───┘                        ▼
    │            │                  ┌────────────────────┐
[Döndü]      [5s doldu]             │   HALF_2_ACTIVE    │ (aynı kurallar)
    │            │                  └─────────┬──────────┘
    ▼            │                            │
(Sıfırla &       │                            ▼
 devam et)       │                  ┌────────────────────┐
                 └─────────────────►│      FINISHED      │
                                    │ • Kazanan belirle  │
                                    │ • Ranked kontrolü  │
                                    │ • match_end yayını │
                                    └────────────────────┘
```

**İlk yarıda kim avcı.**

- **İnsan-insan:** rastgele, ancak tohum **oda kimliğinden** türetilir. Aynı
  oda her zaman aynı rol sırasını verir; maç tekrar oynatılabilir ve rol
  dağıtımı log'dan doğrulanabilir. Eşleştirme oyuncuları rank sırasıyla
  yazdığı için "ilk oyuncu avcı" kuralı sistematik yanlılık üretirdi.
- **Bot maçı:** rastgele değil. **İnsan ilk yarıda KAÇAK'tır** (bot avcı).
  Kaçak rolünde oyuncu avcıyı hiç görmez, yalnızca izini görür; yeni
  ziyaretçinin ilk 45 saniyesi botun en doğal göründüğü yarı olur.

**`WAITING`.** Oda, ilk oyuncunun katılmasıyla açılır ve tüm insan oyuncular
katılana kadar bekler. Bu durumda geri sayım başlamaz, `R(t)` işlemez, konum
paketleri yoksayılır. `T_join` dolarsa maç iptal edilir: oyun hiç başlamadığı
için kimseye hükmen yenilgi yazılmaz, puan üretilmez; bağlı oyuncuya
`ranked: false`, sıfır `deltas` ve boş `winner` ile `match_end` gönderilir.

**`DISCONNECT_GRACE` sonu.** Tek oyuncu kopuksa hükmen yenilir; ikisi de
kopuksa maç geçersizdir (bölüm 2).

### Gelen konum işleme hattı (insan ve bot için ortak)

1. Oda `HALF_1_ACTIVE` veya `HALF_2_ACTIVE` değilse yoksay.
2. İnsan istemcisi için `seq <= LastSeq` kontrolü (bot iç tick kullanır).
3. `now := time.Now()` ile bölüm 1.2 doğrulaması: `has_prev_motion`, `ω_max`
   (kaçak için), `V_izin`, `R(t)`. Kırpma olduysa ve son bildirimden ≥ 400 ms
   geçtiyse ilgili istemciye, bu paketin `seq` değeriyle `clamp` yolla.
4. Doğrulanmış `(now, validX, validY)` kaydını halka tampona yaz.
5. Doğrulanmış konumu ve `vx`, `vy` öngörü vektörünü odaya yayınla.
6. **Simetrik yakalama kararı:** gelen oyuncunun doğrulanmış konumunu diğer
   oyuncunun `[now − 150 ms, now]` penceresiyle karşılaştır;
   `d_min ≤ D_capture` ise yarıyı sonlandır.

> **Uygulama notu — eşzamanlılık:** `Tick` ve gelen paket işleme aynı oda
> durumunu değiştirir. "Tek goroutine, mutex yok" yaklaşımı ancak oda tek bir
> olay döngüsüyle serileştirilirse geçerlidir. Bu, entegrasyonun en büyük
> riskidir ve `go test -race` ile kanıtlanmalıdır.

**Karar — oda başına tek olay döngüsü.** Oda durumuna yalnızca odanın kendi
goroutine'i dokunur. Konum paketleri kayıplı bir kutuya (dolarsa düşer ve
sayılır), bağlantı değişikliği bildirimleri kayıpsız ayrı bir kanala girer;
ikisi de tek 40 ms'lik ticker ile aynı `select` içinde okunur. Geri sayım,
yarı sonu, grace süresi, 200 ms baskı örneklemesi ve bot adımı bu ticker'dan
türetilir; ayrı goroutine'de koşan zamanlayıcı geri çağrısı kullanılmaz. Oda
kodu saati parametre olarak alır, kendisi okumaz. `ServerTs`, paketin
soketten okunduğu andır ve oda içinde monotonluğu döngü zorlar. Hub, kendi
kilidini tutarken odaya bloklanan bir çağrı yapmaz.

**Bağlantı durumu seviye tetiklemelidir.** Hub odaya "şu oyuncu koptu" demez;
"şu oyuncunun durumu değişmiş olabilir" der ve oda gerçeği hub'a sorar. Kenar
tetiklemeli olaylar sıra bozulmasına açıktır: bir sekme kapanırken diğeri
katılırsa "koptu" bildirimi "bağlandı"dan sonra ulaşabilir ve oda bağlı bir
oyuncuyu kopmuş sanar. Olayı işlemek yerine güncel durumu okumak bu hata
sınıfını ortadan kaldırır.

---

## 8. Parametreler

Tüm sabitler `Config` içinde toplanır; koda gömülmez. Oynanış testinde
ayarlanacaktır.

| Parametre | Başlangıç değeri | Açıklama |
|---|---|---|
| `V_kaçak` | 260 birim/sn | Kaçak maksimum hızı |
| `V_avcı` | 225 birim/sn | Avcı maksimum hızı |
| `ω_max` | 4,2 rad/sn | Kaçak maksimum açısal hızı (avcıda ∞) |
| `α` | 0,45 | Dönüş cezası katsayısı — **kesinlikle 0 < α < 1**. Dönülen her radyanın mesafe bedeli ondan türetilir: `k = V_kaçak · α · T_tick / π` = 1,49 birim/rad (bölüm 1.2) |
| `P_max` | 0,25 rad | Dönüş payının tavanı: karelerin paketlere bölünmesi ve ağ titreşimi için. Paket başına eklenmez, zamanla dolar (bölüm 1.2) |
| `R_0` | 500 birim | Başlangıç arena yarıçapı |
| `R_min` | 280 birim | Daralmış arena yarıçapı |
| `D_capture` | 36 birim | Yakalama yarıçapı (~2,5 × görsel yarıçap) |
| `S_max` | 25 birim | Slack bütçesinin tavanı: ağ titreşim toleransı. Paket başına eklenmez, zamanla dolar (bölüm 1.2) |
| `Δt_max` | 0,25 sn | Doğrulama zaman adımının tavanı (taban yoktur) |
| `ε_hareket` | 10⁻³ birim | Bundan kısa yer değiştirme "duruyor" sayılır; `θ` güncellenmez |
| `Δt_initial` | 0,04 sn | Spawn / reconnect sonrası ilk paketin `dt` değeri |
| İstemci render tamponu | 60 ms | Rakip enterpolasyon gecikmesi |
| Dead-reckoning tavanı | 80 ms | Paket gecikmesinde öngörü süresi |
| `T_half` | 45 sn | Yarı süresi |
| `T_shrink` | 15 sn | Daralma penceresi (yarı sonu) |
| `T_countdown` | 2 sn | Başlangıç geri sayımı |
| `T_roleswap` | 3 sn | Rol değişim arası |
| `T_grace` | 5 sn | Tek kopmada bekleme süresi, **oyuncu başına** (bölüm 2) |
| `T_grace_total` | 15 sn | Bir oyuncunun maç boyunca toplam bekleme süresi |
| `T_join` | 10 sn | `WAITING` durumunda oyuncuların odaya katılması için süre |
| Yakalama penceresi | 150 ms | Simetrik kontrol geçmiş penceresi |
| Bot görüş gecikmesi | 2000 ms | Bot kaçağın avcıyı gördüğü gecikme |
| Işık izi gecikmesi | 2000 ms | İnsan kaçağın avcıyı gördüğü gecikme; istemcide uygulanır (bölüm 3.3), değeri `snap.cfg.trail_ms` ile gelir |
| Bot duvar tamponu | 18 birim (2026-12-06'ya kadar 15) | Bot kaçağın duvara dönmeye başladığı mesafe: `V_kaçak / ω_max` + bu tampon (bölüm 1.5) |
| Kaçağın başlangıç noktası | `(0, 0)` | Arenanın merkezi; her yöne 500 birim yer (bölüm 15) |
| Avcının başlangıç noktası | `(−450, 0)` | Kaçaktan 450 birim; her oyuncu diğerine dönük başlar |
| Bot avcı tepki gecikmesi | 350 ms | Bot avcının kaçağı gördüğü gecikme; botun engeli (bölüm 1.5, 15) |
| Bot avcı öne nişanı | en fazla 0,5 sn | Kaçağın o kadar sonraki konumuna yönelir |
| Bot kaçak ileri bakışı | `π / (2·ω_max) + tick` ≈ 414 ms | Türetilir, ayar değildir: daralan arenayı bu kadar önceden hesaba katar (bölüm 1.5) |
| Baskı örnekleme aralığı | 200 ms | Beraberlik bozucu tick'i |
| `clamp` bildirim aralığı | 400 ms | İstemciye kırpma uyarısı kısıtı |

`α ≤ 0` veya `α ≥ 1` değerleri geçersizdir: `α = 1` 180° dönüşte hızı
sıfırlar, `α > 1` negatif hız üretir. Yapılandırma doğrulaması bunu
reddetmelidir.

**Kimlik ve sunum parametreleri (ortam değişkenleri, bölüm 9 Not C ve D)**

| Değişken | Varsayılan | Açıklama |
|---|---|---|
| `GAME_CLIENT_ENABLED` | kapalı | Tanımsızsa kapalıdır. Kapalıyken misafir uç noktası, hesap silme, süpürme ve `/play` yoktur |
| `JWT_GUEST_EXPIRY` | 2 sa | Misafir token ömrü (kayıtlı hesap: `JWT_EXPIRY`, 24 sa) |
| `GUEST_CREATE_PER_HOUR` | 20 | IP başına saatte misafir hesabı; aşılırsa `429`. Yerel geliştirmede geniş tutulur (iki sekme = aynı IP'den iki hesap) |
| `RENAME_PER_HOUR` | 3 | Hesap başına, herhangi bir saatlik pencerede ad değişikliği; aşılırsa `429`. Misafir ve kayıtlı hesap için aynı |
| `GUEST_RETENTION` | 30 gün | Bu kadar süre token almamış misafir hesabı süpürülür |
| `SWEEP_INTERVAL` | 1 sa | Süpürmenin aralığı |
| `SWEEP_MAX_PER_RUN` | 500 | Bir süpürme koşusunun silebileceği en fazla hesap |

---

## 9. Mimari Notlar

### Not A — Çift yollu iletim mimarisi

Ghost Tag ile birlikte GameMesh'te iki ayrı iletim modu belgelenmelidir:

| Mod | Davranış |
|---|---|
| **opaque-relay** | Genel amaçlı. Sunucu yük içeriğini yorumlamaz; yalnızca gönderen kimliğini (`from`) JWT'den yazarak odaya yayınlar |
| **validated-room** | Ghost Tag odaları. Sunucu konum paketlerini açar, süreklilik/atalet/sınır doğrulaması uygular ve ayrık oyun kararlarını (yakalama, yarı geçişi, maç sonucu) üretir |

Odanın modu istemciden değil, eşleştirmenin oda kaydından (`mode` alanı)
gelir; alanı olmayan oda opaque-relay'dir.

README ve `docs` içindeki mevcut "sunucu içeriği yorumlamaz, yalnızca taşır"
tanımı bu ayrımı içerecek şekilde güncellenmelidir.

### Not B — Benchmark kuralı

**Doğrulama hattının sunucu işlem süresi üzerine varsayım yazılmaz.** Sunucu
çekirdeği tamamlandığında `scripts/latencybench` doğrulama hattı devre dışı ve
devrede olacak şekilde çalıştırılır; ölçülen fark `docs/latency.md` ve
`README.md` dosyalarına işlenir.

Mevcut ölçülmüş değerler (referans): sunucu payı mesaj başına 0,02–0,13 ms;
prod'da uçtan uca p50 ~40 ms, tamamı ağ.

Ölçüm üç satırdır:

1. **Opaque relay, değişiklik öncesi ve sonrası** (`main` ile bu dal).
   Validated odalar eklenirken opaque relay'in çerçevesi hub'ın okuma kilidi
   altında kurulur oldu. Bu yol k6 senaryolarına ve yayınlanmış rakamlara
   hizmet eder; gerileme olursa README'deki sayılar yanlışa düşer.
2. **Validated oda**, aynı boyutta `pos` yükü ve aynı frekansla.
3. **`go test -bench`**, yalnızca paket başına yol (doğrulama + halka +
   yakalama); 1 ile 2 arasındaki farkın ne kadarının hesap, ne kadarının JSON
   ve döngü atlaması olduğunu ayırır.

**Validated modlu bench yalnızca yerelde koşar, prod'da asla.** Bench maçları
Ghost Tag sıralamasına puan yazar. İkinci emniyet olarak bench odaları
puansız bayrağıyla (`ranked: false`) oluşturulur; kural ihlal edilse bile
yazma olmaz.

**Tarayıcı ölçümü (2026-11-22).** `latencybench` bir Go istemcisidir;
tarayıcının WebSocket yığını, çizim döngüsü ve girdi gecikmesi farklıdır.
İstemci çalışır çalışmaz gerçek tarayıcıda uçtan uca gecikme ölçülür: bir
sayfada tuşa basılan andan, rakibin sayfasında hareketin **çizildiği kareye**
kadar. İki sayfa aynı makinede, aynı saatle zaman damgası alır; damgalar
yalnızca geliştirici modunda dışarı verilir. Yöntem ve sayı
`docs/latency.md`'ye yazılır. Bu, enterpolasyon tamponunun doğru
ayarlandığının tek kanıtıdır.

Ölçüldü (2026-11-26, `docs/latency.md`, "In a real browser"): tuştan
rakibin ilk çizim karesine p50 49 ms, p95 70 ms; hareket eden rakibin
görüntüsü p50 60,9 ms geride (`interp_ms` 60), kaçağın gördüğü iz p50
2001,9 ms geride (`trail_ms` 2000). İki tampon da `snap.cfg`'deki değerini
uyguluyor.

Ölçümün sınırı: "ekranda görünme", çizimin yapıldığı karedir. Tarayıcının
birleştiricisinin ve ekranın kendi gecikmesi kamerasız ölçülemez ve sayıya
dahil değildir. Ölçüm yerelde yapılır; ağ payı içermez.

### Not C — Misafir kimliği (2026-11-22)

Amaç: kayıt, e-posta, form ve captcha olmadan tek çağrıda oynanabilir bir
kimlik.

**Hesap.** `POST /api/v1/auth/guest`, gövdesiz. Player servisi bir ad ve bir
sır üretir, `players` tablosuna `is_guest = true` satırı yazar ve token
döner. Misafir, sunucunun ürettiği kullanıcı adı ve parolası olan sıradan bir
hesaptır; ayrı bir kimlik sistemi yoktur.

| Konu | Karar |
|---|---|
| Ad | Sunucu üretir (`SwiftFox4821` biçimi: iki kelime listesi ve dört rakam) ve oyuncu hemen oynar. İsteyen sonradan değiştirir (2026-12-02, aşağıda "Ad değiştirme"); hesap açılırken ad sorulmaz |
| Sır | 32 bayt `crypto/rand`, dolgusuz base64url (43 karakter; bcrypt'in 72 bayt sınırının altında). bcrypt'li hâli `password_hash` sütununa yazılır, düz hâli yalnızca oluşturma cevabında bir kez döner. Özet en düşük bcrypt maliyetiyle alınır (2026-12-02, aşağıda) |
| E-posta | Yok. Sütun boş bırakılamadığı için ayrılmış bir adres yazılır: `<player_id>@guest.invalid` (`.invalid`, RFC 2606) |
| Token | 2 saat (`JWT_GUEST_EXPIRY`), `guest: true` iddiası. Oturum kaydı aynı süreyle Redis'te |
| Yenileme | Mevcut `POST /auth/login`, oyuncu kimliği ve sırla (2026-12-02'ye kadar kullanıcı adı ve sırla; o yol da çalışmaya devam eder). Hesap misafirse cevap yine 2 saatlik misafir token'ıdır. Yeni doğrulama kodu yazılmaz |
| Hareket | `last_seen_at`, her token alımında güncellenir |
| Oluşturma sınırı | IP başına saatlik token bucket (`GUEST_CREATE_PER_HOUR`), gateway'de; aşılırsa `429` |
| Misafirin yapamadığı | E-posta vermek ve `POST /score`. `POST /score`'u gateway `guest` iddiasıyla `403` ile keser. `PUT /players/:id` misafire açıktır ama yalnızca ad için: gövdesinde e-posta olan isteği player servisi `is_guest` satırı için `403` ile reddeder; yetkili olan veritabanıdır, token'daki iddia değil |
| Skor | Misafirler Ghost Tag puanı yazar ve tabloda görünür (bölüm 4) |

**Neden kısa token, uzun sır.** Token, WebSocket adresinde sorgu parametresi
olarak taşınır ve vekil loglarına düşebilir; 2 saat bunun etkisini sınırlar.
Sır yalnızca `POST` gövdesinde gider. 30 günlük bir misafir token'ı daha
basitti ama aynı adreste dolaşırdı; ayrı bir yenileme token'ı akışı ise
kaçınılan yeni koddu.

**Misafir sırrı en düşük bcrypt maliyetiyle özetlenir (2026-12-02).** Sır
256 bit rastgeledir; yavaşlatılacak bir tahmin yoktur. İlk sürüm onu
parolalarla aynı maliyetle (12) özetliyordu ve bunun bedeli yayından sonra
göründü: iki tarayıcı oyuna girdiğinde durum sayfasındaki gateway gecikme
paneli p95 900 ms, p99 980 ms gösterdi. O panel gateway'in HTTP isteklerini
ölçer, maç trafiğini değil; yavaş olan istek `POST /api/v1/auth/guest` idi.

| Ölçüm (yerel, M4 Pro, CPU sınırı yok, 20'şer koşu) | Maliyet 12 | Maliyet 4 |
|---|---|---|
| Sırrın özetlenmesi (hesap açma) | 177,7 ms | 0,727 ms |
| Sırrın doğrulanması (her yenileme) | 177,7 ms | 0,730 ms |

Ölçüm depodaki benchmark'tır ve yeniden koşulabilir:
`go test -run '^$' -bench . -benchtime 20x ./pkg/auth/`. Kararı başlatan ilk
ölçüm (2026-12-02, aynı makine) özetleme için 187 ms ve 0,7 ms, doğrulama
için 183 ms vermişti.

Prod'da player pod'u 0,5 CPU ile sınırlıdır; aynı iş orada 0,5–1 sn
kovasına düşer. Prod'daki süre doğrudan ölçülmedi: paneldeki 900/980 ms
kova enterpolasyonudur. Değişiklikten sonra bakılacak sorgu:

```
histogram_quantile(0.95, sum by (le, path) (rate(gamemesh_http_request_duration_seconds_bucket{service="gateway"}[5m])))
```

- Misafir sırrı `bcrypt.MinCost` (4) ile özetlenir. **Kayıtlı kullanıcının
  parolası maliyet 12'de kalır.**
- Giriş kodu değişmez: bcrypt maliyeti özetin içinden okur. Maliyet 12 ile
  özetlenmiş eski misafir sırları çalışmaya devam eder.
- Eski özet ilk başarılı girişte düşük maliyetle yeniden yazılır; yalnızca
  misafir satırında ve yalnızca özetin maliyeti en düşükten yüksekse. Yazma
  başarısız olursa giriş yine başarılıdır; bir sonraki girişte yeniden
  denenir. Bunu yapmamak, bugünkü misafirlerin her yenilemede eski bedeli
  süpürülene kadar ödemesi demekti.
- Yeni doğrulama kodu yine yazılmadı: SHA-256 ve sabit zamanlı karşılaştırma
  daha hızlı olurdu ama ikinci bir doğrulama yolu demekti; en düşük
  maliyetli bcrypt aynı yolu kullanır ve bedeli zaten milisaniyenin altına
  indirir.

**Ad değiştirme (2026-12-02).** `PUT /api/v1/players/:id`, gövdede
`username`. Kayıtlı hesap için eskiden beri vardı; artık misafire de açık.
Hesap açılırken ad yine üretilir: bu, oyuncunun yoluna adım eklemeden ona
sonradan seçme hakkı verir.

| Konu | Kural |
|---|---|
| Karakterler | Yalnızca ASCII harf ve rakam (`a–z`, `A–Z`, `0–9`) |
| Uzunluk | 3–16. Yalnızca oyuncunun **seçtiği** ada uygulanır; üretilen adlar 17 karaktere çıkabilir (`PatientUrchin1234`) ve geçerlidir |
| Yasaklı kelimeler | Açık kaynaklı küfür listelerinden derlenmiş Türkçe, İngilizce ve yedi Avrupa dili (2026-12-07, aşağıda "Yasaklı kelime listeleri"), büyük-küçük harf ayırmadan. Gündelik kelimelerin içinde geçmeyenler adın herhangi bir yerinde, geçenler ve kısa olanlar yalnızca adın tamamı olarak aranır. Harf yerine yazılan rakamlar (`0 1 3 4 5 7`) harfe çevrilerek, uzatılan harfler (`fuuuck`) teke indirilerek de bakılır |
| Ayrılmış adlar | `Bot` (botun maçta görünen adı), `Player` (tabloda adsız oyuncunun yer tutucusu), `you` (arenadaki etiket) ve yönetici izlenimi veren adlar (`admin`, `moderator`, `gamemesh` ve benzerleri) |
| Tekillik | Büyük-küçük harf ayırmadan: `SwiftFox` varken `swiftfox` alınamaz. Kontrol uygulamada yapılır; veritabanı kısıtı büyük-küçük harfe duyarlı kalır (bölüm 11) |
| Sıklık | Hesap başına saatte en fazla 3 değişiklik (`RENAME_PER_HOUR`); aşılırsa `429`. Pencere kayar: her değişiklik yapıldıktan bir saat sonra sayılmaz olur. Yalnızca gerçekleşen değişiklik sayılır; reddedilen deneme ve aynı adın yeniden gönderilmesi sayılmaz. Sayaç Redis'tedir; Redis'e ulaşılamazsa değişiklik yapılmaz (`503`) |
| Misafir ve e-posta | Misafir yalnızca adını değiştirir. Gövdesinde `email` olan misafir isteği, ad da içerse bütünüyle reddedilir (`403`) |
| Cevaplar | `200` yeni profil; `400` kurala uymayan ad; `403` misafirin e-postası ya da başkasının profili; `409` alınmış ad; `429` saatlik sınır |

Nerede uygulanır:

| Yol | Uygulanan |
|---|---|
| `PUT /players/:id` ile ad değişikliği, misafir ve kayıtlı hesap | Kuralların tamamı |
| `POST /auth/register` | Yasaklı kelimeler, ayrılmış adlar ve büyük-küçük harf ayırmayan tekillik. Uzunluk eskisi gibi 3–32 kalır (bench hesapları ve eski API bozulmasın) |
| `POST /auth/guest` (üretilen ad) | Hiçbiri; kelime listeleri zaten elle seçilmiştir. Bir test, üretilebilecek hiçbir adın yasaklı listeye takılmadığını doğrular |

Kayıt da denetlenir, çünkü kayıt herkese açıktır ve e-posta doğrulaması
yoktur: kurallar yalnızca ad değiştirmeye konsaydı, isteyen tek istekle
`Bot` ya da küfürlü bir adla kayıt olup tabloya girerdi. Var olan satırlara
dokunulmaz; kurallar yazma anında uygulanır.

**Yasaklı kelime listeleri (2026-12-07).** İlk liste elle yazılmış 61
kelimeydi ve bilerek küçüktü. Oyun yayına girince küfürlü adların geçtiği
görüldü; liste açık kaynaklı listelerle değiştirilmedi, onlarla büyütüldü:

| Konu | Karar |
|---|---|
| Kaynak | LDNOOBW (Shutterstock, CC BY 4.0) ve `ooguz/turkce-kufur-karaliste` (CC BY-SA 4.0), belirli bir commit'e sabitlenmiş; eski 61 kelime ve hiçbir listede olmayanlar elle eklenir. Oyun sektörünün ortak, açık bir listesi bulunamadı |
| Diller | Türkçe ve İngilizce kelime kelime okundu. Almanca, İspanyolca, Fransızca, İtalyanca, Portekizce, Felemenkçe ve Lehçe listelerinden yalnızca ölçümün kefil olduğu kelimeler alınır (aşağıda); en ağır kelimeleri elle eklenir. Latin harfli olmayan listeler ada yazılamadığı için alınmaz |
| Katman | Her kelime dokuz dilin en sık 50.000'er gündelik kelimesine karşı ölçülür. Hiçbirinin içinde geçmeyen kelime adın her yerinde aranır; geçen (`anal`: `kanal`) ve dört harften kısa olan yalnızca adın tamamı olarak. Geçtiği kelimeler aynı kelimenin çekimiyse (`fucked`) bir insan onu elle üst katmana alır |
| Uzatılan harf | Bir kelime, tekrarlanan harfler teke indirilerek de aranır; yalnızca bu, daha önce geçen gündelik bir kelimeyi reddettirmiyorsa (`boobs` teke inince `bobs` olur ve aranmaz) |
| Okunmayan diller | Listeleri gerçek adlar ve sıradan kelimeler de taşır (`anita`, `regina`, `peter`, `pesce`). Onlardan yalnızca beş harf ve üstü, hiçbir gündelik kelimenin içinde geçmeyen ve kendisi de gündelik kelime olmayanlar alınır; gerisi dışarıda kalır |
| Elle çıkarılanlar | Listede olup küfür olmayanlar (`allah`, `dolu`, `meme`, `saksofon`, `hardcore`), gerçek adlar (`amina`, `anas`, `lolita`) |
| Mevcut hesaplar | Dokunulmaz; kural yalnızca yeni yazılan ada uygulanır |
| Oyuncuya söylenen | Hangi kelimenin takıldığı söylenmez: "That name is not allowed. Try another one." |

Listeler `internal/player/namelists` altındadır ve servise derleme anında
gömülür; derlemede, testte ve çalışırken hiçbir şey indirilmez. Onları
`scripts/namelists` üretir; elle verilen kararlar `hand/` altındaki dört
dosyadadır ve liste dosyaları elle değiştirilmez. Türetilmiş listeler,
kaynaklardan biri öyle istediği için CC BY-SA 4.0 lisanslıdır.

Ölçüm bir tabandır, güvence değildir: dil başına 50.000 kelime bilir, kişi
ve yer adlarını bilmez. Ölçümün kaçırdığı ve elle yakalanan kelimeler
(`eksikleri`, `klasikte`, `zomerdag`) `hand/whole.txt` dosyasındadır.

Ayrılmış adlar listesinde **deploy'un duman testi hesabının adı yoktur.**
Servis deploy araçlarını bilmez (yukarıda, "Kuralın canlıda neye uyduğu
kontrol edilir"). Hesap var oldukça adı alınmıştır ve büyük-küçük harf
ayırmayan tekillik türevlerini de kapatır; hesap yokken adın alınabilmesi
bölüm 11'de yazılıdır.

**Ad değişikliği oturumları iptal etmez.** Değişiklikten önce alınmış bir
token süresi dolana kadar eski adı taşır (misafirde en fazla 2 saat). Kendi
istemcimiz değişikliğin ardından token'ını yeniler (bölüm 3.6); başka bir
sekme ya da başka bir istemci eski adla görünmeye devam edebilir (bölüm 11).
Sunucu "maç dışında" koşulunu denetlemez: bir odadaki ad odaya katılırken
token'dan alınır ve maç boyunca değişmez, dolayısıyla maç ortasında API'den
yapılan bir değişiklik o maçı etkilemez.

**Oyuncu kimliğiyle giriş.** `POST /auth/login`'in `identifier` alanı
kullanıcı adı ve e-postanın yanında oyuncu kimliğini de kabul eder; yalnızca
36 karakterlik standart UUID yazımıyla. O yazım bir kullanıcı adı olamaz
(tire içerir ve 32 karakterden uzundur) ve bir e-posta olamaz (`@` yoktur),
dolayısıyla hangi hesabın kastedildiği belirsiz kalmaz. Olmayan kimlik ile
yanlış sır aynı `401`'i alır. Bütün hesaplar için geçerlidir; oyuncu
kimliği zaten gizli değildir (maçta rakibe görünür) ve tek başına hiçbir
şey açmaz.

**Hesap silme.** `DELETE /api/v1/players/me`, kayıtlı ve misafir hesap için
aynıdır. Tek veritabanı işleminde satır (istatistikleriyle) silinir ve
outbox'a `PlayerDeleted` olayı yazılır. Oyuncunun **bütün** oturumları iptal
edilir: bunun için oturum deposu oyuncu başına bir dizin tutar
(`sessions:{player_id}`); dizin olmadan silinen hesabın diğer token'ları
sürelerinin sonuna kadar geçerli kalırdı. `PlayerDeleted` olayını dinleyen
leaderboard servisi oyuncuyu tablolardan ve `player:stats`'tan çıkarır,
WebSocket servisi açık bağlantılarını kapatır.

**Süpürme.** Player servisinde `SWEEP_INTERVAL` aralıklı döngü, silme ile
aynı yolu kullanır. İki kural:

| Kural | Koşul |
|---|---|
| Hareketsiz misafir | `is_guest` ve `last_seen_at`, `GUEST_RETENTION`'dan eski |
| Bench hesabı | E-posta `%@latencybench.invalid` **ve** kullanıcı adı `bench%` **ve** 24 saatten eski (koşmakta olan bir ölçümün hesabı silinmesin) |

**Kuralın canlıda neye uyduğu kontrol edilir.** Süpürme prod'da ilk
çalıştığında (2026-12-01) deploy'un duman testi hesabını da sildi: hesap o
gün `benchsmoke` adını ve `bench_smoke@latencybench.invalid` adresini, yani
bench hesabının iki işaretini taşıyordu. Bayrağı açan deploy kendi duman
testini geçemedi, geri dönüş de aynı testte takıldı; prod önceki sürümde
hizmet vermeyi sürdürdü. Çözüm süpürmeye özel durum eklemek olmadı: servis
deploy araçlarını bilmez. Hesap bench adlarının dışına taşındı
(`deploysmoke`, `docs/deployment.md`) ve CI'ın `lint` işi duman testi
hesabının bu iki işareti taşımadığını denetler. Çıkarılan ders: bir silme
kuralı yazılırken, canlıda başka neyin o kurala uyduğu da sorulur.

Her koşu en fazla `SWEEP_MAX_PER_RUN` hesap siler ve kural başına kaç hesap
sildiğini loglar; bir hata tablonun tamamını silemez. Bench kuralı, prod
ölçümlerinden kalan ve parolası saklanmadığı için giriş yapılamayan
hesapları kapatır; prod veritabanına dışarıdan bağlanılmaz. `latencybench`
bundan sonra koşu sonunda kendi hesaplarını silme uç noktasıyla siler.

**Hız sınırlayıcının düzeltmesi.** Mevcut IP sınırlayıcı 10 dakika boşta
kalan IP'nin kovasını unutuyordu; saatlik bir kova böylece 10 dakikada
sıfırlanırdı. Unutma süresi artık kovanın tamamen dolma süresinden kısa
olamaz. Bu, Ghost Tag'den bağımsız bir hata düzeltmesidir.

### Not D — İstemcinin sunumu ve yayın bayrağı (2026-11-22)

**Yer.** İstemci aynı depoda, `web/` altındadır. Build çıktısı gateway
servisine `embed.FS` ile gömülür ve oradan sunulur. Gerekçe: yeni imaj yok,
CORS yok (sayfa ve API aynı kaynak), deploy yolu kanıtlanmış. Ayrı bir
statik servis ileride gerekirse bölünür.

| Konu | Karar |
|---|---|
| Yollar | `/play/` sayfayı, `/play/assets/*` özet adlı dosyaları sunar. Joker yol yoktur |
| Önbellek | Sayfa `no-cache`; özet adlı dosyalar bir yıl, `immutable` |
| Başlıklar | `Content-Security-Policy` (yalnızca kendi kaynağı; satır içi betik yok), `X-Content-Type-Options: nosniff`, çerçeve yasağı |
| Build | Çıktı depoya işlenmez. Dockerfile'da özeti sabitlenmiş bir Node aşaması yalnızca gateway imajı için çalışır; Node son imaja girmez |
| CI | `web` işi: tip denetimi, birim testleri, build. `ci-ok` kapısına bağlıdır |
| Yerel geliştirme | Vite sunucusu `/api` ve `/ws`'i yerel gateway'e vekiller; kaynak aynı kalır |

**Yayın bayrağı.** `GAME_CLIENT_ENABLED` tanımsızsa kapalıdır. Kapalıyken
misafir uç noktası, hesap silme, süpürme ve `/play` yoktur; prod'un
davranışı değişmez. `main`'e birleşen her parça otomatik deploy edildiği
için, bu adımın kodu prod'a kapalı girer. Yayına alma, bayrağı açan ve
Ingress'e `/play` yolunu ekleyen tek satırlık ayrı bir PR'dır; onay o
PR'dır.

Ters koruma: bayrak açık ama istemci gömülü değilse (Node aşaması
çalışmadan derlenmiş bir gateway) servis üretim ortamında başlamayı
reddeder.

**Kök adres oyuna götürür (2026-12-02).** `https://api.gamemesh.app/`
tarayıcıyla açılınca oyuncu `/play/`'e yönlenir; adresi elle yazan ya da
bağlantının sonunu silen biri JSON'la karşılaşmaz.

| Konu | Karar |
|---|---|
| Kim yönlenir | `Accept` başlığında `text/html` isteyen (tarayıcılar). `*/*` gönderen `curl` gibi araçlar ve başlıksız istekler bugünkü JSON özetini almaya devam eder |
| Nasıl | `302`, `Location: /play/`, `Cache-Control: no-store`, `Vary: Accept`. Geçicidir: bayrak kapanırsa tarayıcıda hatırlanmış bir yönlendirme kalmaz |
| Bayrak kapalıyken | Herkes JSON alır; yönlendirme yoktur |
| JSON özeti | Bayrak açıkken oyunun yolunu da taşır (`play`) |
| Ingress | Değişmez: `/` zaten `Exact` olarak gateway'e gider |

Deploy'un duman testi ve depodaki diğer araçlar kök adresi istemez
(`/health`, `/api/v1/…` ve `/ws` kullanırlar); yönlendirme onları etkilemez.

---

## 10. v1 Kapsamı

| v1 kapsamında | v1 dışında |
|---|---|
| Tek mod: 1v1, iki yarılı, rol değişimli | İkinci mod, harita seçimi, zorluk seviyesi |
| Misafir JWT ile tek tıkla anında giriş; isteyen adını değiştirir (2026-12-02) | E-posta/şifre kaydı, addan öte profil düzenleme |
| 5 sn matchmaking + bulunamazsa doğrulamalı asimetrik bot | Geçmiş insan maçlarının Ghost replay arşivi |
| Sunucu yön/hız doğrulaması + `R(t)` arena daralması; istemci `clamp`'i yeniden oynatır (2026-12-06) | Girdi tabanlı reconciliation, sunucuda geçmiş geri sarma |
| Masaüstü (fare/klavye) + mobil (yüzer thumbstick) | Özel oda kurma, arkadaş davet linki |
| Günlük ve genel Redis skor tablosu | Kozmetik mağaza, başarımlar, sohbet |

---

## 11. Bilinen Sınırlar

- **Tek sunucu örneği.** Oyun durumu ilgili WebSocket odasının belleğinde
  yaşar. Eşleştirme servisi aynı odadaki oyuncuları aynı sunucu örneğine
  yönlendirmek zorundadır; replikalar arası yayın yoktur.
- **Puansız maç oranı.** Bot maçlarının hariç tutulması ve aynı çift günlük
  puan kilidi birlikte uygulandığında, düşük eşzamanlı oyuncu havuzunda
  maçların büyük bölümü puansız gerçekleşebilir ve skor tablosu erken dönemde
  seyrek görünebilir. `ranked_match_ratio` metriği bunu izler.
- **Rollout sırasında maç kaybı.** Sunucu kapanırken odalar iptal edilir;
  maç ortasındaki oyuncular maçı sonuçsuz kaybeder (hükmen yenilgi yazılmaz).
  Tek sunucu örneği kısıtının doğrudan sonucudur.
- **`LeaderboardUpdated` olayının iki üreticisi var.** Leaderboard servisi
  (REST skor güncellemeleri) ve WebSocket servisi (Ghost Tag maç sonucu).
  Anahtarlar ve yazım mantığı `internal/leaderboard` içinde ortak olsa da
  olayın sahipliği tek serviste değildir.
- **Ayrık oyun mesajları da en-fazla-bir-kez.** `snap`, `half_end` ve
  `match_end` oyun trafiğiyle aynı gönderim kuyruğunu kullanır; kuyruğu dolu
  yavaş bir istemci bunları kaçırabilir. `snap` yeniden bağlanmada tekrar
  gönderilir.
- **Kümelenmiş paketlerde dönüş kırpılır ve fark, istemci düzeltene kadar
  büyür.** 2026-12-06'dan beri dönüşün de bir payı vardır (`P_max`, bölüm
  1.2) ve aşağıdaki ölçüm o paydan öncesine aittir; pay bir buçuk tick'lik
  dönüşü karşılar, daha uzun bir kümede durum yine budur. Paysız hâli: Paketleri ağda kümelenen ve o sırada en yüksek hızda dönen bir
  kaçağın kümedeki paketleri yaklaşık sıfır `Δt` görür ve dönüşü kırpılır.
  Kaybedilen açı, istemci en yüksek hızda dönmeye devam ettikçe geri
  kazanılmaz: sonraki zamanında gelen paketler de kırpılır. Ölçülen (25 Hz,
  80 ms boşluk ardından 1 ms arayla üç paket, sonra üç zamanında paket):
  sunucu yönü istemcinin 0,17 rad gerisinde kalır; konum farkı kümeden
  sonra 5,1 birim, üç zamanında paketten sonra 12,1 birimdir ve paket başına
  2–3 birim büyür. İstemci `clamp` mesajını uygulayınca kapanır; `clamp` en
  fazla 400 ms'de bir gönderildiği için bu, en kötü durumda ~10 paketlik bir
  sapmadır.
- **Keskin dönen kaçak, ağ olmasa da sık düzeltiliyordu** (2026-12-06'ya
  kadar; dönüş payı ve doğrusal dönüş bedelinden beri aynı ölçümde hiç
  düzeltilmiyor, bölüm 18). Öncesi: yukarıdaki durum
  için paketlerin kümelenmesi gerekmez (ölçüm 2026-12-05, bölüm 17). İstemci
  tam sunucunun sınırında döner (`ω_max`), kare başına; sunucu ise dönüşü
  paket başına, varış aralığıyla ölçer. 60 Hz çizen bir sayfanın 40 ms'lik
  paketleri iki ya da üç kare taşır; üç kare taşıyan paketin istediği
  dönüş sınırı aşar (izlenen: 0,168 rad sınıra karşı 0,175–0,31 rad) ve bir
  kez kırpılınca dönüşün kalanı da kırpılır. Aynı makinede, ağsız, gerçek
  tarayıcıda 600 ms'de bir 90° dönen kaçak dakikada 121 `clamp` aldı, avcı
  hiç almadı; hiç dönmeyen kaçak simülasyonda hiç kırpılmaz. Düzeltmelerin
  her biri küçüktür (ortanca 0,9 birim).
  Yeniden oynatma (bölüm 3.1) bunların sayısını değiştirmez; büyüklüğünü
  ağ gecikmesinden bağımsız kılar. Tetikleyiciyi kaldırmak, doğrulama
  kuralını ya da istemcinin dönüş hızını değiştirmek demektir; yapılmadı
  (bölüm 17).
- **Yeniden oynatma, sunucunun gerçekten geride kaldığı mesafeyi geri
  vermez.** Dönüş kırpılırken sunucu paket paket geride kalır ve istemci
  bunu en fazla 400 ms'de bir öğrenir; o ana kadar biriken fark, yeniden
  oynatmadan sonra da düzeltmenin büyüklüğüdür. Simülasyonda dönüş aralığına
  göre p95 44 ms'de 1,9 – 12,9, 90 ms'de 2,5 – 22,3 birimdir (bölüm 17);
  150 ms'de, ölçümün deseniyle, 29 birimdir (yakalama mesafesi 36).
  Tarayıcıda 90 ms'nin üstü ölçülmedi.
- **Kaybolan bir paket akışı durdurur.** Oyun trafiği tek TCP akışıdır
  (WebSocket); kaybolan bir parça yeniden gönderilene kadar arkasındaki
  paketler bekler. Ölçülen (2026-12-05, bir ev bağlantısından prod'a 20
  dakika): 6000 isteğin 31'i olağandan 60 ms'den fazla geç yanıtlandı,
  tipik gecikme 180 ms. %0,5 kayıp taklit edildiğinde rakibin paketleri
  arasında 54 saniyede 11–13 kez 100 ms'yi aşan boşluk oluştu. Yeniden
  oynatma buna dokunmaz. Olası yollar başka bir taşıma (WebTransport, WebRTC
  veri kanalı) ya da daha uzun bir enterpolasyon tamponudur; hiçbiri
  ölçülmedi ve v1 dışındadır.
- **Avcının gördüğü kaçak, yolun süresi kadar eskidir.** Canlı görüntü
  `interp_ms` (60 ms) artı iki oyuncunun sunucuya tek yön süreleridir:
  ölçülen, ağsız 61,5 ms; her oyuncuda 44 ms gidiş-dönüşle 106,6 ms.
  Yakalama kararı ekrandaki görüntüyle değil sunucunun konumlarıyla verilir
  (bölüm 1.3); aradaki farkın oyunda nasıl hissedildiği ölçülmedi.
- **Dönüş hız cezası paket başına uygulanıyordu** (2026-12-06'ya kadar).
  `V_izin` tek adımın dönüşünden hesaplanıyordu, dolayısıyla en yüksek
  hızda dönen bir kaçağın 1 saniyede kat edebildiği mesafe paket hızına
  bağlıydı. Ölçülen: 10 Hz'de 244,36; 25 Hz'de 253,74; 60 Hz'de 257,39;
  120 Hz'de 258,70 birim (`260 · (1 − α · ω_max / (π · hız))`); sık gönderen
  istemci dönerken en fazla %6 daha hızlıydı. Doğrusal dönüş bedeliyle
  (bölüm 1.2) ölçülen, dört hızda da 253,74 birimdir.
- **Spawn sonrası ilk saniye küçük bir pay taşır.** İlk paket gerçek bekleme
  süresi yerine sabit `Δt_initial` (0,04 sn) ile ölçüldüğü için, taze
  spawn'dan sonraki ilk saniyede kat edilebilen mesafe `V + S_max`'i en fazla
  `V · Δt_initial` kadar aşar ve paket hızına hafifçe bağlıdır: avcı 25 Hz'de
  250,0, 60 Hz'de 255,3; kaçak 285,0 ve 291,1. Hareket kurulduktan sonra her
  1 saniyelik pencere tam `V + S_max` ile sınırlıdır.
- **`pos` paketi JSON.** 76 baytın yarısı anahtar adları. v1 sınırların
  %7'sinde kaldığı için sorun değil; N oyunculu moda geçişte ikili format
  değerlendirilmelidir.
- **Misafir sırrı `localStorage`'da durur.** Sayfada betik çalıştırabilen
  biri (XSS) sırrı okuyup hesabı devralabilir. Bir misafir hesabının etki
  alanı bir skor satırıdır ve sayfanın içerik güvenlik politikası riski
  azaltır; kabul edilmiş bir sınırdır.
- **Genel tablodaki `POST /score` istemcinin bildirdiği puanı kabul eder.**
  Kimliği doğrulanmış her oyuncu genel tabloya istediği puanı yazabilir. Bu,
  Ghost Tag'den eski bir zayıflıktır ve bu adımda düzeltilmedi; misafir
  token'ları bu uç noktadan engellenir ki tek tıkla açılan hesaplar onu
  kolaylaştırmasın. Ghost Tag tabloları etkilenmez: onlara yalnızca sunucu
  yazar.
- **IP hız sınırı gateway kopyası başınadır.** Sınırlayıcı süreç içidir;
  birden fazla gateway kopyasında bir IP'nin payı kopya sayısıyla çarpılır.
  Prod tek kopyadır.
- **`MatchFound` en-fazla-bir-kez iletilir.** Eşleşme anında WebSocket'i
  kopuk olan istemci bildirimi kaçırır; oda `T_join` sonunda iptal olur ve
  istemci yeniden kuyruğa girer. Oyuncu bunu birkaç saniyelik ek bekleme
  olarak görür.
- **Silinen hesabın token'ı gateway'den 5 saniyeye kadar geçer.** Gateway
  "oturum geçerli" kararını `SESSION_CACHE_TTL` kadar önbellekte tutar; bu
  sürede istek player servisine ulaşır ve `404` alır. Ölçülen: silmenin
  hemen ardından `404`, 6 saniye sonra `401`. Oturum önbelleğinin mevcut
  ödünleşimidir.
- **Puanlı maçın ortasında silinen hesap.** Bağlantısı kapanır, maç hükmen
  biter ve sonuç yazılırken kimliği Ghost Tag tablolarına geri girer;
  tablo temizliği ondan önce çalışmıştır. Dar bir durumdur; kayıt adsız bir
  satır olarak kalır.
- **Tablo temizliği beş denemeden sonra bırakılır.** `PlayerDeleted`
  olayını işleyen tüketici beş kez üst üste başarısız olursa (Redis o kadar
  süre kapalıysa) olay bir daha teslim edilmez.
- **Açılış ayarı bir modele dayanır.** 2026-12-01'e kadar bota karşı her
  kaçak ilk 5 saniyede yakalanıyordu; başlangıç noktaları ve bot avcının
  engeli bunun için değiştirildi (bölüm 15). Yeni ayarın dayandığı "hatalı
  insan" modelinin parametreleri uydurmadır: simülasyon ayarların yönünü
  gösterir, gerçek oyuncuların ne yapacağını değil. Bilinenler: yerinde duran
  kaçak hâlâ 1,8 saniyede yakalanır; hata yapmayan kaçak (oyunun kendi kaçak
  botu) yeni ayarda bota 45 saniye boyunca hiç yakalanmaz. Bilinmeyenler:
  insanın avcı olduğu yarı (gerçekçi bir avcı simüle edilmedi; senaryolu
  kovalayan avcı bot kaçağı eski ayarda da yeni ayarda da yakalayamıyor) ve
  insan-insan maçında merkezden başlamanın etkisi.
- **Hareket formülü iki dilde yazılıdır.** Go ve TypeScript uygulamalarını
  bir arada tutan şey altın vektör dosyasıdır (bölüm 3.5); vektörlerin
  kapsamadığı bir girdide ayrışma, oyunda `clamp` olarak görünür.
- **Ad denetimi atlatılabilir ve bir adı sıfırlayacak araç yoktur.**
  Yasaklı kelimeler açık listelerden gelir (bölüm 9, Not C) ve eskisinden
  çok daha fazlasını durdurur, ama araya harf koymak, kelimeyi bölmek,
  listede olmayan bir dil ya da yazım kullanmak onu yine geçer. Başka
  kelimelerin içinde geçen kelimeler (`puta`, `anal`) yalnızca adın tamamı
  olarak durdurulur: `xXputaXx` geçer. Tersine, birkaç masum ad reddedilir
  (`Yamashita`, `Penisilin`, `Shiitake`, `Scunthorpe`): içlerindeki kelime
  adın her yerinde aranır ve bedeli kabul edilmiştir. Uygunsuz bir ad tabloya girdiğinde onu elle
  değiştirecek ya da sıfırlayacak bir yönetim aracı yoktur; yapılabilecek
  tek şey hesabın silinmesidir, o da prod veritabanına elle dokunmak
  demektir. Denetim yalnızca yazma anında çalışır; kurallardan önce var olan
  adlara dokunulmaz.
- **Türkçe harfli ad seçilemez.** Adlar yalnızca ASCII harf ve rakamdır:
  `Cagri` olur, `Çağrı` olmaz. Karşılığında benzer görünen harflerle taklit
  (Kiril `а`) ve `ı`/`İ` büyük-küçük harf sorunu doğmaz.
- **Büyük-küçük harf ayırmayan tekillik bir uygulama kontrolüdür.**
  Veritabanı kısıtı büyük-küçük harfe duyarlı kalır; aynı anda gelen iki
  istek `SwiftFox` ve `swiftfox` adlarını birlikte alabilir. Kısıtı
  veritabanına taşımak, prod'da yalnızca harf büyüklüğüyle ayrılan iki ad
  varsa başarısız olacak bir şema değişikliğidir ve prod veritabanına
  bakılmadan bilinemez; o yüzden yapılmadı. Kontrol dizin kullanmaz
  (`lower(username)` karşılaştırması tabloyu tarar); bugünkü tablo boyutunda
  sorun değildir.
- **Eski oturum eski adı taşır.** Ad değişikliği oturumları iptal etmez;
  değişiklikten önce alınmış bir token süresi dolana kadar (misafirde 2
  saat, kayıtlı hesapta `JWT_EXPIRY`) eski adla maça girer. O oturumla biten
  puanlı bir maç eski adı `player:stats`'a geri yazar; tablo, oyuncunun yeni
  token'la oynadığı ilk puanlı maça kadar eski adı gösterir. Kendi
  istemcimiz ad değişince token'ını yenilediği için bu, aynı hesabı iki
  sekmede ya da başka bir istemciyle kullanan oyuncunun durumudur.
- **Yenilemesini adla yapan eski bir sekme, başka yerde yapılan ad
  değişikliğinden sonra hesabı kaybeder.** Yenilemenin oyuncu kimliğine
  taşınmasından (2026-12-06) önce açılmış ve hâlâ açık duran bir sekme
  token'ını saklanan kullanıcı adıyla yeniler. Oyuncu adını aynı profilin
  başka bir sekmesinde değiştirirse, o sekmenin bir sonraki yenilemesi
  hesabın artık taşımadığı adla yapılır ve `401` alır; eski
  istemci bunu silinmiş hesap sanar (bölüm 3.6, tablonun yenileme `401`
  satırı), saklanan kimliği atar ve yeni bir misafir açar. Depo profil
  içinde ortak olduğu için aynı profilin öteki sekmeleri de bir sonraki
  açılışta o yeni misafiri bulur; hesap sırrıyla birlikte kaybolur. Yeni
  istemcinin bunu önlemek için yapabileceği bir şey yoktur: hatalı yol o
  sekmede çalışan eski koddadır. Sekme yeniden yüklenince durum biter.
- **Tablo oyuncunun kendi satırını adla işaretler.** Satırda oyuncu
  kimliği yoktur (bölüm 4), istemci kendi satırını adının eşitliğinden
  tanır. Ad değişince işaret, sunucu satırı yeni adla güncelleyene kadar
  (`PlayerUpdated` tüketilene ya da bir sonraki puanlı maç yazılana kadar)
  kaybolur; satır o arada eski adla durur.
- **Ad değiştirme sınırı hesaba bağlıdır, kişiye değil.** Yeni bir misafir
  hesabı yeni bir hak demektir; onu sınırlayan, IP başına saatlik hesap açma
  sınırıdır (`GUEST_CREATE_PER_HOUR`).
- **Art arda iki ad değişikliği tabloya ters sırada ulaşabilir.**
  `PlayerUpdated` olayları birden fazla işçiyle (`EVENT_WORKERS`, 8)
  tüketilir ve tüketici sırayı gözetmez; art arda yapılan iki değişiklikten
  eskisi tabloda kalabilir. Oyuncunun bir sonraki puanlı maçı doğru adı
  yazar.
- **Duman testi hesabının adı korunmuyor.** Hesap var oldukça adı ve
  harf büyüklüğü türevleri alınamaz. Hesap silinmişse adı herkes alabilir
  (kayıtla bugün de alınabiliyordu) ve deploy, hesap başka bir adla yeniden
  kurulana kadar duman testini geçemez (`docs/deployment.md`).

---

## 12. Çok Oyunculuya Genişleme Kapıları (1 Avcı + N Kaçak)

v1 iki kişilik çalışsa da aşağıdaki yapılar şimdiden çoğul tasarlanır:

- **Harita tabanlı oyuncu durumu:** `Player1 / Player2` yerine
  `Players map[PlayerID]*PlayerState`.
- **Rol ve yakalanma durumu:** her oyuncunun kendi `Role` ve
  `CapturedAt *time.Time` alanı. 1v1'de ilk yakalamada yarı biter; 1vN'de
  bitiş koşulu `active_runners == 0` olarak güncellenir.
- **Oda yayını:** tüm durum mesajları oyuncu dizisi taşır; istemci çizim
  döngüsü dizideki her elemanı rolüne göre çizer (canlı nokta veya 2 sn
  gecikmeli iz).
- **Sunucu örneği bağımsızlığı:** oyun kuralları tek sunucu varsayımına
  yaslanmaz; yalnızca eşleştirmenin aynı odaya aynı örneği atadığını varsayar.

---

## 13. Uygulama Kararları (2026-11-16)

Sunucu çekirdeği uygulanmadan önce verilen ve yukarıdaki bölümlere işlenen
kararlar:

| Konu | Karar | Bölüm |
|---|---|---|
| Eşzamanlılık | Oda başına tek olay döngüsü, tek 40 ms ticker, saat parametre | 7 |
| Zarf | Gelen `action: relay`, giden yeni `type: Game` | 6 |
| `sts` birimi | Oda başlangıcından itibaren ms | 6 |
| Oda modu | Eşleştirmenin oda kaydından, istemciden değil | 9 |
| Skor yazım yolu | Doğrudan Redis; oda kimliğiyle idempotans; sonra `LeaderboardUpdated` | 4 |
| `WAITING` durumu | `T_join` = 10 sn; dolarsa iptal, puansız, hükmen yenilgi yok | 7, 8 |
| İki oyuncu da koparsa | Maç geçersiz, puansız, kazanan yok | 2 |
| Sunucu kapanışı | Odalar iptal, hükmen yenilgi yazılmaz | 2, 11 |
| `win_streak` | Bu galibiyet dahil (sonraki) değer; tavan 5 maç | 4 |
| Hız bonusu | Kazananın kendi avcı yarısındaki yakalama süresi | 4 |
| `match_end` örneği | 58 hatalıydı (5'in katı seri bonusuyla üretilemez); 61 | 6 |
| Bench | Validated mod yalnızca yerelde; bench odaları puansız | 9 |
| Bağlantı durumu | Seviye tetiklemeli: oda bildirimi işlemez, gerçeği hub'a sorar | 7 |
| Oda paniği | Yakalanır, loglanır; maç geçersiz ve puansız; `room_panic` sayacı | 2, 5 |
| İlk yarı avcısı | İnsan-insan: oda kimliğinden tohumlu rastgele. Bot maçı: insan KAÇAK | 7 |
| Rol sırası telemetrisi | İlk yarı avcısının kazanma oranı ölçülür | 5 |
| Ölçüm planı | Opaque relay öncesi/sonrası ayrı satır | 9 |
| Hız toleransı | Paket başına `B_jitter` yerine zamanla dolan slack bütçesi (`S_max`); mesafe adımı alttan kırpılmaz | 1.2, 8 |
| Grace sayacı | Oda başına değil oyuncu başına | 2 |
| Dönüş sınırı | `Δt_min` tabanı tamamen kaldırıldı; ayrı dönüş kredisi yok; `ε_hareket` altında `θ` güncellenmez | 1.2, 8 |
| Spawn sonrası ilk saniye payı | Olduğu gibi kalır; bilinen sınır | 11 |
| Toplam grace | Oyuncu başına maç toplamı `T_grace_total` = 15 sn | 2, 8 |
| Bot kaçak duvarı | Dönüş yarıçapı (`V_kaçak / ω_max` + 15) kadar önce döner; adımını hattın `Δt`'siyle planlar; tam maçta `bot_clamp == 0` | 1.5, 8 |

---

## 14. İstemci Adımının Kararları (2026-11-22)

Tarayıcı istemcisi uygulanmadan önce verilen ve yukarıdaki bölümlere işlenen
kararlar:

| Konu | Karar | Bölüm |
|---|---|---|
| Teknoloji | Çatısız TypeScript + Canvas, Vite; durum `requestAnimationFrame` döngüsünde; HUD düz DOM | 3.5 |
| Yer | Aynı depo; build çıktısı gateway'e `embed.FS` ile gömülür | 9 Not D |
| Misafir kimliği | Tek çağrı; 2 saatlik `guest: true` token; ad sunucudan (bölüm 16 ile değişti: üretilir, isteyen değiştirir); IP başına saatlik sınır | 9 Not C |
| Yenileme | Sunucunun ürettiği sır ve mevcut `POST /auth/login`; sır dolgusuz base64url, bcrypt'li saklanır (bölüm 16: oyuncu kimliğiyle, en düşük maliyetle) | 9 Not C |
| Kimliğin saklanması | Token ve sır `localStorage`'da; D1 ölçümü için | 3.6, 5 |
| Sessiz yenileme | `401` ve `1008`'de, ayrıca maç dışında süre bitmeden | 3.6 |
| Sabitler | `snap.cfg` ile sunucudan; istemciye gömülmez. Liste, yerel tahminin ve `R(t)`'nin ihtiyacını kapsar | 3.5, 6 |
| Altın vektörler | Go ve TypeScript testleri aynı dosyayı okur; Go referanstır | 3.5 |
| Yayın bayrağı | `GAME_CLIENT_ENABLED`, tanımsızsa kapalı; yayına alma ayrı tek satırlık PR | 9 Not D |
| Skor okuma | `GET /api/v1/leaderboard/ghosttag`; yalnızca ad, puan, sıra | 4 |
| Takma ad | Maç sonucu yazılırken JWT'deki `username`'den `player:stats`'a | 4 |
| Hesap silme | `DELETE /api/v1/players/me`; bütün oturumlar iptal, tablo kayıtları silinir | 9 Not C |
| Süpürme | Hareketsiz misafirler ve bench hesapları; koşu başına üst sınır ve silinen sayının logu | 9 Not C |
| Misafir ve genel tablo | Misafir token'ı `POST /score`'dan engellenir; uç noktanın kendi zayıflığı bilinen sınır olarak kalır | 9 Not C, 11 |
| Hız sınırlayıcı | Boşta unutma süresi kovanın dolma süresinden kısa olamaz (bağımsız hata düzeltmesi) | 9 Not C |
| Telemetri | Tur tamamlama, ikinci tur ve D1'in sayaç tanımları; oyuncu etiketi yerine kısa ömürlü Redis işaretleri | 5 |
| Tur tamamlama | Hükmen biten ve geçersiz maç tamamlanmış sayılmaz | 5 |
| Tarayıcı ölçümü | Tuştan rakibin çizim karesine; yerelde; ekran gecikmesi dahil değil | 9 Not B |
| Sıra | Önce uçtan uca oynanabilir, sonra cila; iki sekmeli yerel insan-insan maçında durulur | — |
| İlk 2 saniyede iz | İz tamponu yarı başında avcının başlangıç noktasıyla dolar (istemci yazılırken verildi) | 3.3 |
| Konum hassasiyeti | Yuvarlanmaz; `pos` 110–130 bayt | 3.5 |
| Daralırken ileri bakış | Karakter, paketin varacağı andaki yarıçapın içinde tutulur | 3.5 |
| İstemcide kalan sabitler | Oyun kuralı olmayan sekiz sunum ve bağlantı ayarı | 3.5 |
| Gömme dizini | Build çıktısı `internal/gateway/webui/embedded/app`; izlenen bir README derlemeyi ayakta tutar | 9 Not D |
| Maç sonu nedeni | İstemci iki `half_end`'den çıkarır; baskı adıyla söylenir | 3.7 |
| Yarı başı işareti | Kaçağa "RUN!", avcıya "CATCH!"; sunucu sabitlerine dokunulmaz | 3.7 |
| Roller | Renkle birlikte şekille ayrılır | 3.7 |
| Sekmeye özel kimlik | `?guest=tab`, yalnızca yerel deneme için | 3.6 |

**Kapsam dışı:** ikinci oyun modu, özel oda ve davet bağlantısı, Ghost
replay arşivi, sohbet, profil düzenleme (ad değiştirme bölüm 16 ile kapsama
girdi), kozmetik, başarımlar, ses, CDN'e
taşıma, kopyalar arası relay. Bunlar README'nin Roadmap bölümüne yazılır,
koda değil.

---

## 15. Oynanış Ayarı: Açılış (2026-12-01)

**Sorun.** Bota karşı oynayan insan ilk yarıda kaçaktır ve ne yaparsa yapsın
yaklaşık 3 saniyede yakalanıyordu. Neden: kaçak `(+225, 0)`'da, arkasındaki
duvara 275 birim uzakta başlıyordu; duvara yaklaşık 1 saniyede varıyor, avcı
ise oraya `(450 + 275 − 36) / 225 ≈ 3,06` saniyede ulaşıyordu. Kaçak avcıyı
2 saniye geriden gördüğü için gelişini de göremiyordu. Başlangıçta hangi
yöne baktığı sonucu değiştirmiyordu.

**Ölçüm.** Karar bir simülasyonla verildi ve simülasyon kalıcı testtir
(`internal/ghosttag/tuning_test.go`). Yarıları gerçek oda oynar: bot avcı
odanın kendi tick'iyle, kaçağın paketleri insan paketlerinin girdiği yoldan,
yakalama, daralma ve yarı sonu odanınkiyle. Modellenen yalnızca kaçaktır ve
her kaçak modeli avcıyı insan gibi `trail_ms` geriden görür. Ağ, istemcinin
tahmini ve insanın avcı olduğu yarı simülasyonda yoktur.

"Hatalı insan" modeli (0,3–0,9 sn'de başlar, 0,25–0,4 sn'de bir karar
verir, 25 dereceye kadar sapar, ara sıra duraksar), ayar başına 400 yarı:

| Ayar | Medyan | 5 sn içinde yakalanan | 5–45 sn arası | Kurtulan |
|---|---|---|---|---|
| Eski ayar | 3,4 sn | %100 | %0 | %0 |
| Eski noktalar, bot tepkisi 350 ms | 5,5 sn | %47 | %41 | %12 |
| Eski noktalar, bot tepkisi 500 ms | 45+ sn | %15 | %32 | %53 |
| Merkez, başka değişiklik yok | 4,3 sn | %100 | %0 | %0 |
| Merkez, tepki 250 ms, öne nişan 0,25 sn | 12,9 sn | %17 | %75 | %9 |
| **Merkez, tepki 350 ms, öne nişan 0,5 sn (seçilen)** | 15,3 sn | %17 | %66 | %17 |
| Merkez, tepki 350 ms, öne nişan 0,25 sn | 19,6 sn | %14 | %63 | %23 |
| Merkez, tepki 250 ms, öne nişan yok | 23,0 sn | %6 | %70 | %25 |

Bot hızını %90 ya da %80'e düşürmek ve kaçağı merkezde başlatmak tek
başlarına sonucu neredeyse değiştirmedi; en etkili tek ayar botun tepki
gecikmesidir ve 250 ile 500 ms arasında çok diktir. Hata yapmayan kaçak için
arası yoktur: oyunun kendi kaçak botu ya saniyeler içinde yakalanır ya hiç
yakalanmaz; yayılmayı insanın hatası yaratır.

**Kararlar**

| Konu | Karar | Bölüm |
|---|---|---|
| Kaçağın başlangıç noktası | Merkez, `(0, 0)` (eski: `(+225, 0)`) | 1.2, 8 |
| Avcının başlangıç noktası | `(−450, 0)` (eski: `(−225, 0)`) | 1.2, 8 |
| Bot avcı tepki gecikmesi | 350 ms (eski: yok) | 1.5, 8 |
| Bot avcı öne nişanı | En fazla 0,5 sn (eski: 1 sn) | 1.5, 8 |
| Bot kaçak ileri bakışı | Daralan arenayı `π / (2·ω_max) + tick` önceden hesaba katar; duvar tamponu 15 birim olarak kalır | 1.5, 8 |
| `bot_clamp == 0` ölçütü | Tek faz yerine faz taramasıyla sınanır | 1.5 |
| Simülasyon | Kalıcı test; seçilen dağılımı bantlarla korur, eski ayarda sorunu yeniden üretir | — |

Testin koruduğu bantlar (1000 yarı, tohumlu): ilk 5 saniyede yakalanan en
fazla %25, medyan 8–30 sn, kurtulan %5–35. Ölçülen: medyan 16,3 sn, %15,1,
%15,5. Aynı dosyadaki ikinci test eski ayarla en az %90'ın ilk 5 saniyede
yakalandığını doğrular; o test geçmezse simülasyon artık sorunu göstermiyor
demektir.

Sonraki ayar kararı da ölçümle başlar: tam ızgara (başlangıç noktaları × bot
tepkisi × öne nişan × avcı hızı, altı kaçak modeli) şu komutla basılır,
yaklaşık 25 saniye sürer:

```
GHOSTTAG_SIM=1 go test -run TestTuningGrid -v ./internal/ghosttag/
```

---

## 16. Ad ve Kimlik Kararları (2026-12-02)

**Sorun.** Yayından sonra oyuncu kendi adını hiçbir yerde görmüyordu:
karakterin altında "you" yazıyor, üretilen ad yalnızca puanlı maçtan sonra
tabloda çıkıyor, bot maçı puansız olduğu için hiç çıkmıyordu. İstenen: ad
üretilmeye devam etsin ve oyuncu hemen oynasın; isteyen değiştirsin; ad her
yerde görünsün ve her girişte hatırlansın; kök adres oyuna götürsün. Kabul
ölçütü aynıdır (bölüm 3.7) ve ad değiştirme o yolu uzatmaz.

Bu adımın arkasına saklanacağı bir yayın bayrağı yoktur: oyun yayındadır
ve `main`'e giren her parça prod'a çıkar. Sunucu değişiklikleri bu yüzden
yayındaki istemciyle uyumludur (kullanıcı adıyla yenileme çalışmaya devam
eder) ve istemci değişikliği sunucununkinden sonra girer.

**Kararlar**

| Konu | Karar | Bölüm |
|---|---|---|
| Ad | Üretilir, isteyen değiştirir. Bölüm 14'teki "adı sunucu üretir, oyuncu giremez" kararı bu kadarıyla değişti | 9 Not C |
| Misafirin değiştirebildiği | Yalnızca ad; e-posta misafire kapalı kalır. `POST /score` da | 9 Not C |
| Ad kuralı | ASCII harf ve rakam, 3–16; yalnızca seçilen ada | 9 Not C |
| Yasaklı kelimeler | Açık listelerden derlenir, ölçümle iki katmana ayrılır (2026-12-07; ilk karar küçük bir elle yazılmış listeydi); atlatılabileceği bilinerek | 9 Not C, 11 |
| Ayrılmış adlar | `Bot`, `Player`, `you` ve yönetici izlenimi verenler; duman testi hesabının adı koda yazılmaz | 9 Not C, 11 |
| Tekillik | Büyük-küçük harf ayırmadan, uygulamada | 9 Not C, 11 |
| Kuralların kapsamı | Ad değişikliğinde tamamı (misafir ve kayıtlı); kayıtta yasaklı kelimeler, ayrılmış adlar ve tekillik, uzunluk 3–32 kalır | 9 Not C |
| Değiştirme sıklığı | Hesap başına saatte 3; aşılırsa `429`. Yoksa ad, tabloya yazı yazma aracına dönüşür | 9 Not C |
| Yenileme | Oyuncu kimliği ve sırla; kullanıcı adıyla giriş de çalışır | 3.6, 9 Not C |
| Ad değişince | İstemci token'ını yeniler ve WebSocket'i yeniden açar; oturumlar iptal edilmez | 3.6, 9 Not C |
| Ne zaman | Yalnızca maç dışında; arama ekranında düzenleme kuyruğu bekletir | 3.7 |
| Adın görünmesi | Üst şeritte ve arama ekranında, bot maçında da; arenadaki etiket "you" kalır | 3.7 |
| Tablo | `PlayerUpdated` ile; yalnızca istatistik kaydı varsa | 4 |
| Misafir sırrı | En düşük bcrypt maliyetiyle özetlenir; parolalar maliyet 12'de kalır; eski özet ilk girişte yeniden yazılır | 9 Not C |
| Kök adres | Tarayıcı `302` ile `/play/`'e; araçlar JSON alır; bayrak kapalıyken herkes JSON | 9 Not D |

**Sıra.** Dört ayrı değişiklik, hiçbiri bir diğerinin üstüne kurulmadan:
bu doküman; sunucunun kimlik yolu (ad değişikliği, kurallar, sıklık sınırı,
oyuncu kimliğiyle giriş, sırrın özeti, tabloda adın güncellenmesi); kök
adres; istemci (adın gösterilmesi, düzenleme, yenilemenin oyuncu kimliğine
taşınması). İstemci, sunucu değişikliği prod'a girdikten sonra açılır:
yenilemesini oyuncu kimliğiyle yapan bir istemci, onu henüz tanımayan bir
sunucudan `401` alır ve oyuncusunu yeni bir misafir sanardı.

**Bilerek yapılmayanlar.** Adı elle sıfırlayan bir yönetim aracı; Türkçe
harfli adlar; tekilliği veritabanında zorlayan kısıt; ad değişince
oturumların iptali; "maç dışında" koşulunun sunucuda denetlenmesi. Her
birinin sonucu bölüm 11'de yazılıdır.

---

## 17. Düzeltmenin Yeniden Oynatılması (2026-12-06)

**Sorun.** Farklı ülkelerden iki oyuncu arasındaki maçta oyun "ping'li"
hissediliyordu: kendi karakteri ara ara geri çekiliyor, takılıyordu.
Sunucunun paketi tuttuğu süre milisaniyenin altındadır (`docs/latency.md`);
sorun orada değildi.

**Ölçüm.** Yöntem, düzenek ve bütün sayılar `docs/latency.md`'dedir
("Corrections over a distance"). Gerçek tarayıcı ve gerçek sunucu, taklit
edilen ağ; kaçak klavyeyle 600 ms'de bir 90° döner:

| Ağ (oyuncu başına gidiş-dönüş) | `clamp`/dk | Düzeltme başına çekilme, ortanca / p95 (birim) | Geriye giden paket (54 sn'de) |
|---|---|---|---|
| Yok (0 ms) | 121 | 0,9 / 3,4 | 0 |
| 44 ms | 133 | 10,8 / 22,0 | 79 |
| 44 ms + 5 ms titreşim | 136 | 12,3 / 21,7 | 81 |
| 44 ms + %0,5 kayıp | 133 | 12,2 / 35,1 | 71 |
| 90 ms | 120 | 46,9 / 67,9 | 127 |

Avcı hiçbir koşuda `clamp` almadı. İki ayrı şey ölçüldü:

- **Tetikleyici ağdan bağımsızdır.** Keskin dönen kaçağın paketleri ağ
  olmasa da kırpılır (bölüm 11); kırpma küçüktür ve 400 ms'de bir bildirilir.
- **Büyüklük ağla artar.** İstemci `clamp` gelince sunucunun konumuna
  geçiyordu; o konum bir gidiş-dönüş önce gönderilmiş bir pakete aittir.
  Karakter o sürede kat ettiği yolu kaybediyordu (260 birim/sn ile 44 ms'de
  11 birim). Geri çekilen istemcinin sonraki paketi bir öncekinin gerisini
  bildiriyor, o arada ilerlemiş olan sunucu bunu dönüş sayıp yeniden
  kırpıyordu (simülasyonda kırpılan paket oranı ağsız %54, 44 ms'de %89).
  Yakalama mesafesi 36 birimdir; 90 ms'de bir düzeltme bundan büyüktü.

Prod'da aynı gün oynanan oturumun üç dakikasında sunucu işlediği 1014
konum paketinin 277'sini kırptı ve hiç paket düşürmedi.

**Değerlendirilen yollar.** Her biri tek başına, istemcinin kendi tahmin
koduyla kurulan bir simülasyonda denendi (simülasyon bugünkü durumu
tarayıcıdaki ölçüme yakın verir: 44 ms'de dakikada 149 `clamp`, çekilme
8,6 / 18,9). Sayı, düzeltmelerin karakteri saniyede toplam kaç birim
çektiğidir:

| Yol | 44 ms | 90 ms | 44 ms + 15 ms titreşim | Bedeli |
|---|---|---|---|---|
| Bugünkü durum | 28,9 | 91,6 | 37,9 | — |
| **`clamp` paketini söyler, istemci yeniden oynatır (seçilen)** | 4,7 | 4,4 | 5,0 | Protokole bir alan, istemcide kare geçmişi. Düzeltme sayısı aynı kalır |
| Sunucu dönüşe 0,25 rad pay tanır | 4,1 | 80,5 | 4,2 | Doğrulama kuralı, TypeScript eşi ve altın vektörler değişir; kaçak bir anda 0,25 rad fazla dönebilir. Uzak oyuncuda yetmez |
| İstemci sınırın %90'ında döner | 2,6 | 40,5 | 29,1 | Kaçak %10 yavaş döner (denge); titreşimde ve uzak oyuncuda yetmez |
| Yalnızca 2 birimden büyük kırpma bildirilir | 5,8 | 87,1 | 7,6 | Sunucu ile istemci daha uzun süre ayrı kalır; uzak oyuncuda yetmez |
| Girdi tabanlı otoriter simülasyon | ölçülmedi | ölçülmedi | ölçülmedi | Protokol, doğrulama hattı ve bot yeniden yazılır |

Seçilen yol, tek başına hem 44 hem 90 ms'yi belirgin iyileştiren tek yoldur
ve oyunun kuralına dokunmaz. Yeniden oynatma ile dönüş payı birlikte
1,6 / 2,2 / 1,7 verir; pay, tetikleyiciyi de azaltan sonraki adım olabilir.
Bu adımda yapılmadı: kuralı değiştirir ve tek başına ölçülmesi gerekir.

Tablo tek bir tuş desenidir (600 ms'de bir dönüş) ve o desen, 40 ms'lik
gönderim ile 400 ms'lik bildirim kısıtına hep aynı biçimde denk gelir.
Dönüş aralığı 450 ile 900 ms arasında yedi değerle denendiğinde düzeltme
başına çekilmenin p95'i:

| Gidiş-dönüş | Bugünkü durum | Yeniden oynatma | Yeniden oynatma + dönüş payı |
|---|---|---|---|
| 44 ms | 12,9 – 21,5 | 1,9 – 12,9 | 0,8 – 1,2 |
| 90 ms | 37,2 – 61,7 | 2,5 – 22,3 | 1,5 – 1,6 |

600 ms, yeniden oynatmanın 90 ms'deki en iyi durumudur. Ortanca her durumda
1,0 – 2,4 birimdir; büyük kalan düzeltmeler, sunucunun `clamp` gönderdiği
anda istemcinin gerçekten gerisinde olduğu mesafedir (bölüm 11).

**Kararlar**

| Konu | Karar | Bölüm |
|---|---|---|
| Düzeltme | İstemci sunucunun konumuna geçer ve `clamp`'in söylediği paketten sonraki karelerini yeniden uygular | 3.1 |
| Protokol | `clamp`'e `seq` eklenir | 6 |
| Paketsiz düzeltme | Son kabul edilen paketin `seq`'i; yoksa alan yok | 6 |
| `seq`'siz `clamp` | Eski davranış: yeniden oynatma yok | 3.1, 6 |
| Kare geçmişi | 1 sn; yarı başında ve yer `snap`'ten alınınca boşalır | 3.1, 3.5 |
| Çizim | 150 ms'lik yumuşatma aynı kalır | 3.5 |
| Doğrulama kuralı, altın vektörler | Değişmez | 1.2, 3.5 |
| Bildirim kısıtı | 400 ms aynı kalır | 1.2 |
| Yayın | Bayrak yok; eski istemci yeni sunucuyla, yeni istemci eski sunucuyla çalışır | 6 |

**Beklenen ve ölçüt.** Simülasyonda çekilme, ölçümün tuş deseniyle, 44 ms'de
1,7 / 3,5, 90 ms'de 1,7 / 2,5 birime iner (ortanca / p95) ve geriye giden
paket kalmaz; başka dönüş aralıklarında p95 yukarıdaki tablodaki kadar
büyür. Ölçüt, aynı düzenekte gerçek tarayıcıyla 44 ve 90 ms'de çekilmenin
ağsız düzeye (p95 3,4 birim) yakın olması, ağsız koşunun ve avcının
değişmemesidir.
Sonuç, ne çıkarsa, kod değişikliğiyle birlikte `docs/latency.md`'ye yazılır.
`clamp` mesajlarının sayısı düşmez. Prod'daki sayaç mesajları değil kırpılan
paketleri sayar ve simülasyonda az düşer (44 ms'de paketlerin %89'undan
%68'ine): geri çekilmenin yol açtığı kırpmalar kalkar, dönüşünkiler kalır.
İyileşme, `?debug=1` katmanındaki `clamps` satırının "last moved" değerinde
görülür.

**Sonuç (2026-12-06).** Aynı düzenekte, değişiklikten önce ve sonra, gerçek
tarayıcıyla (`docs/latency.md`, "After the replay"); düzeltmenin karakteri
oynattığı mesafe, ortanca / p95:

| Ağ (oyuncu başına) | Önce | Sonra | Geriye giden paket, önce → sonra |
|---|---|---|---|
| Yok | 0,33 / 2,85 | 0,44 / 2,67 | 0 → 0 |
| 44 ms | 12,86 / 21,78 | 1,07 / 3,77 | 89 → 0 |
| 44 ms + 5 ms titreşim | 12,91 / 26,67 | 1,56 / 4,91 | 76 → 1 |
| 90 ms | 44,13 / 65,11 | 1,83 / 8,13 | 107 → 1 |

Ölçüt 44 ms'de tuttu, 90 ms'de tutmadı (p95 8,13). Kalan büyük düzeltmeler
gidiş-dönüşten gelmez: her birinde sunucu, adını verdiği pakette istemcinin
bildirdiği konumun 5 – 28 birim gerisindeydi. Bu, tetikleyicinin kendisidir
ve bu adımın dışındadır (aşağıda, "Bilerek yapılmayanlar"). Yakalama
mesafesinden büyük düzeltme, 90 ms'de bütün maçta 137'de 91'den 210'da 1'e
indi.

**Sıra.** İki ayrı değişiklik: bu doküman ile ölçümün yazımı; sonra tek
değişiklikte sunucu ve istemci. İkisi birlikte girer, çünkü ölçüt ikisini
birlikte gerektirir ve alan iki yönde de uyumludur.

**Bilerek yapılmayanlar.** Tetikleyicinin kaldırılması (dönüş payı ya da
istemcinin dönüş hızı); girdi tabanlı reconciliation ve sunucuda geçmiş
geri sarma; paket kaybındaki duraksamalar için başka bir taşıma ya da daha
uzun bir enterpolasyon tamponu. Her birinin sonucu bölüm 11'de yazılıdır.

---

## 18. Dönüş Payı ve Doğrusal Dönüş Bedeli (2026-12-06)

**Sorun.** Yeniden oynatma (bölüm 17) düzeltmenin ağdan gelen kısmını
kaldırdı; düzeltmelerin kendisi kaldı. Keskin dönen kaçak hâlâ saniyede iki
kez düzeltiliyor ve 90 ms gidiş-dönüşte bunların bir kısmı büyük (tarayıcıda
p95 8 – 12 birim, en büyüğü 30 – 44). Büyük olanlarda sunucu, adını verdiği
pakette istemcinin gerçekten gerisindeydi.

**Neden iki ayrı şey.** Simülasyonda (istemcinin kendi tahmin koduyla,
yedi dönüş aralığı, her biri 120 sn; `docs/latency.md`) kırpmalar nedenine
göre ayrıldı:

- **Açı.** Sunucu dönüşü paket başına ölçer, istemci kare başına döner; üç
  kare taşıyan paket sınırı aşar ve bir kez kırpılınca dönüşün kalanı da
  kırpılır. Büyük düzeltmeler buradan gelir.
- **Mesafe.** Sunucu dönüş cezasını paketin tamamına, istemci kare kare
  uyguluyordu; ceza adımın süresiyle çarpıldığı için sunucunun verdiği
  mesafe istemcinin kullandığından paket başına ~0,15 birim azdı. Fark
  slack'ten karşılanıyor, slack tam hızda koşan oyuncuda hiç dolmadığı için
  bitiyor ve ondan sonra dönen her paket kırpılıyordu. Küçük ama sürekli
  düzeltmeler buradan gelir.

Düzeltme sayısı (dakikada) ve düzeltme başına çekilmenin p95'i (birim),
yedi dönüş aralığının en küçüğü ve en büyüğü:

| Gidiş-dönüş | | Bugün (yeniden oynatma) | + dönüş payı | + pay + doğrusal bedel |
|---|---|---|---|---|
| Yok | sayı | 140 – 149 | 115 – 140 | 0 |
| | p95 | 1,3 – 2,0 | 0,9 – 1,2 | — |
| 44 ms | sayı | 143 – 150 | 115 – 140 | 0 |
| | p95 | 1,9 – 12,9 | 0,8 – 1,2 | — |
| 90 ms | sayı | 149 – 150 | 115 – 140 | 0 |
| | p95 | 2,5 – 22,3 | 1,5 – 1,6 | — |
| 150 ms | sayı | 148 – 150 | 115 – 140 | 0 |
| | p95 | 11,3 – 41,5 | 2,5 – 2,6 | — |

Pay tek başına büyük düzeltmeleri kaldırır, sayıyı değil; doğrusal bedel
tek başına ikisini de kaldırmaz (44 ms'de sayı 121 – 150, p95 2,4 – 14,6).
İkisi birlikte, modelde, hiç kırpma bırakmaz. Bu bir modeldir: kare
süresinde ve zamanlayıcılarda gürültü yoktur, ve yeniden oynatmada 90 ms
için üç kat iyimser çıkmıştı. Beklenen "sıfır" değil, "sıfıra yakın"dır.

**Kararlar**

| Konu | Karar | Bölüm |
|---|---|---|
| Dönüş toleransı | Zamanla dolan, tavanlı pay; `Δt` tabanı geri gelmez | 1.2 |
| Payın tavanı | 0,25 rad. 0,168 (bir tick'lik dönüş) simülasyonda 0 – 40 ms titreşimde dakikada 3 – 8 düzeltme bırakıyor, 0,25 bırakmıyor | 1.2, 8 |
| Dönüş bedeli | Dönülen radyan başına sabit mesafe, `k = V_kaçak · α · T_tick / π`; hız çarpanı kalkar | 1.2, 8 |
| `α` | Aynı kalır (0,45); `k` ondan türetilir, ayrı bir ayar değildir | 8 |
| İstemci | Payı harcamaz; bedeli aynı formülle, kare başına öder | 3.5 |
| `snap.cfg` | Değişmez. Payın tavanı yalnızca vektör dosyasının sabitlerindedir | 3.5, 6 |
| Altın vektörler | Yeniden üretilir; biçime `turn_slack` eklenir | 3.5 |
| Bot | Adımını yeni bedelle planlar; duvar tamponu 15 → 18 birim | 1.5, 8 |
| Yayın | Bayrak yok; eski istemci yeni sunucuyla, yeni istemci eski sunucuyla bugünkünden kötü olmamalı | — |

**Dürüst oyuncu için ne değişir.** Dönen kaçak saniyede 253,74 birim gider.
Bugün de sunucunun 25 Hz'de izin verdiği budur; 60 Hz'lik istemci kendini
257,39 sanıyor ve geri çekiliyordu. Pay dürüst istemciyi hızlandırmaz.

**Değiştirilmiş istemci için ne değişir.** Herhangi bir `T` saniyede dönüş
en fazla `ω_max · T + 0,25` radyandır (eskiden `ω_max · T`): düz gittiği
~60 ms'nin ardından bir kez 0,25 rad (14°) fazla. Sık paket göndermenin
dönüşteki hız kazancı (120 Hz'de %2) kalkar.

**Bot.** Kuralın deneme uygulamasında bot taramasının (her tick deseni,
insan davranışı ve 0 – 159 ms başlangıç kayması: 1440 maç) 4 hücresinde bot
kaçak, 25/55 ms'lik tick'lerle daralan duvarda takılıp düzeltildi: yeni
bedelle dönüşteki hızı %0,3 kadar değişir ve duvar tamponunun payı
yetmiyordu. Tampon 16'da tarama temizdir; 18 seçildi (sınırın iki birim
üstü). Açılış ayarının bantları (bölüm 15) her iki değerde de tutar.

**Ölçüt.** `web/bench/corrections.spec.ts` ile, değişiklikten önce ve sonra,
gerçek tarayıcıda: dönen kaçağın düzeltme sayısı dakikada ~125'ten 10'un
altına, çekilmenin p95'i 3 birimin altına iner; avcı ve ağsız koşu
bozulmaz. Bot taraması ve açılış bantları yeşil kalır. Ne çıkarsa
`docs/latency.md`'ye yazılır.

**Sonuç (2026-12-06).** Aynı ölçümle, gerçek tarayıcıda, değişiklikten önce
ve sonra (`docs/latency.md`, "After the turn allowance"); kaçağın dakikadaki
düzeltme sayısı ve çekilmenin p95'i:

| Ağ (oyuncu başına) | Önce | Sonra |
|---|---|---|
| Yok | 122 / 2,22 | 0 |
| 44 ms | 132 / 4,43 | 0 |
| 44 ms, yön başına ± 5 ms | 131 / 4,44 | 0 |
| 90 ms | 137 / 7,34 | 0 |

"Sonra" iki kez koşuldu, ikisinde de sıfır; kaçak her koşuda 54 saniyede
~13 770 birim yol aldı (saniyede 255), yani koşup dönüyordu. Avcı önce de
sonra da hiç düzeltilmedi. Ölçüt tuttu. Sunucunun kendi sayacı sıfır
değildir: "sonra" koşularının sekiz tam maçında işlenen 35 926 paketin 56'sı
kırpıldı (%0,16); bunların ölçüm penceresinin dışında nerede oluştuğu
izlenmedi. Ölçülen ayrıca: 1 saniyedeki en büyük dönüş, pay doluyken, 10,
25, 60 ve 120 Hz'de `ω_max + P_max` = 4,45 rad; bot taraması 0/1440.

Ölçülmeyen: gerçek oyuncular, gerçek mesafe, paket kaybı, fare ve dokunmatik
kontrol (ölçüm klavyeyledir).

**Sıra.** Bu doküman; sonra tek değişiklikte kural (Go ve TypeScript, vektör
dosyasıyla birlikte), bot ve ölçüm. Kural iki dilde birlikte değişmek
zorundadır: onları bağlayan vektör testidir.

**Bilerek yapılmayanlar.** Paket kaybındaki duraksamalar: 10 saniyede bir
200 ms'lik duraksama taklidinde düzeltme sayısı dakikada 143 – 150'den 22'ye
iner ama kalanlar büyüktür (p95 23 – 27 birim). `α`'nın ya da `ω_max`'ın
yeniden ayarlanması. Slack'in tam hızda da dolması.
