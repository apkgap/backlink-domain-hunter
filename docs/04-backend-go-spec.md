# 04 — Backend Go Detailed Technical Specification

## 1. Go Dependencies ที่แนะนำ (`go.mod`)
เลือกใช้เฉพาะแพ็กเกจ Pure Go ที่เสถียรและไม่ต้องการ CGO (เพื่อให้ `wails build` บน Windows จบได้โดยไม่ต้องลง MinGW/GCC):
* `github.com/wailsapp/wails/v2` — Desktop runtime & bindings
* `github.com/go-rod/rod` — Headless Chromium controller (เสถียรและเขียนง่ายกว่า chromedp)
* `github.com/PuerkitoBio/goquery` — DOM parsing & CSS selectors
* `golang.org/x/net/publicsuffix` — แยก Registrable Domain (eTLD+1) อย่างแม่นยำ (รองรับ `.co.th`, `.ac.th`)
* `golang.org/x/time/rate` — Rate limiting สำหรับ Crawler & RDAP/Whois
* `modernc.org/sqlite` — Pure-Go SQLite driver
* `github.com/xuri/excelize/v2` — สร้างไฟล์ `.xlsx` แท้หลายชีตพร้อม Styling
* `github.com/likexian/whois` — Fallback TCP Port 43 Whois สำหรับ TLD ที่ไม่รองรับ RDAP (เช่น `.th`)
* `log/slog` (Standard Library) — Structured Logging

---

## 2. โมดูลย่อยและข้อกำหนดการทำงาน (Module Specifications)

### 2.1 URL Normalizer & Domain Resolver (`internal/crawler/urlutil.go`)
* **ฟังก์ชัน `ExtractRootDomain(host string) (string, error)`:**
  * แปลงเป็น lowercase และตัดพอร์ต (`:80`, `:443`)
  * ตรวจสอบว่าไม่ใช่ IP Address (หากเป็น IP ให้คืนค่า IP ตรงๆ)
  * เรียก `publicsuffix.EffectiveTLDPlusOne(host)` เพื่อให้ได้ `example.co.th` หรือ `example.com`
* **ฟังก์ชัน `NormalizeCrawlURL(rawURL string) (string, error)`:**
  * ตัด `#fragment` ทิ้ง
  * ลบ Tracking Query Parameters: `utm_source`, `utm_medium`, `utm_campaign`, `utm_term`, `utm_content`, `fbclid`, `gclid`, `mc_cid`, `mc_eid`, `ref`
  * เรียงลำดับ Query Parameters ที่เหลือตามตัวอักษร
  * กรองนามสกุลไฟล์ที่ไม่ใช่หน้าเว็บออกทันที: `.jpg`, `.jpeg`, `.png`, `.gif`, `.webp`, `.svg`, `.ico`, `.pdf`, `.zip`, `.rar`, `.mp4`, `.mp3`, `.css`, `.js`, `.woff2`
  * ปฏิเสธ URL ที่ยาวเกิน `250` ตัวอักษร (ป้องกัน Infinite Trap)

### 2.2 Sitemap & Robots Discovery (`internal/crawler/sitemap.go`)
* ยิง `GET https://{host}/robots.txt` (Timeout 8s) เพื่อดึงบรรทัด `Sitemap: ...`
* หากไม่พบ ลองยิง `/sitemap.xml` และ `/sitemap_index.xml`
* รองรับทั้ง `<urlset>` (รายชื่อหน้าเว็บ) และ `<sitemapindex>` (ไฟล์ Sitemap ซ้อนไฟล์ย่อย — จำกัดความลึกไม่เกิน 3 ชั้น และรองรับ `.xml.gz` ด้วย `compress/gzip`)
* **Safety Cap:** จำกัดจำนวน URL ที่โหลดจาก Sitemap เข้าคิวไม่เกิน `MaxPagesPerSite * 3` เพื่อป้องกันเว็บข่าวขนาดยักษ์ทำ RAM เต็ม

### 2.3 Hybrid Fetcher & `go-rod` Renderer (`internal/crawler/renderer.go`)
* **Browser Lifecycle Manager (Singleton per Scan Session):**
  * เรียก `launcher.LookPath()` เพื่อหา **Google Chrome** หรือ **Microsoft Edge** ที่มีอยู่แล้วบน Windows (ไม่ต้องโหลด Chromium 150MB ใหม่)
  * ตั้งค่า Flags: `--headless=new`, `--disable-gpu`, `--no-sandbox`, `--disable-dev-shm-usage`
  * จำกัดจำนวนแท็บพร้อมกันด้วย Semaphore (default = 2, max = 4)
  * **Request Hijacking (สำคัญมาก):** ดักจับ Resource Type ที่ไม่จำเป็น (`Image`, `Media`, `Font`, `Stylesheet`) และโดเมน Tracker (`google-analytics.com`, `googletagmanager.com`, `facebook.net`) แล้วสั่ง `FailRequest(proto.NetworkErrorReasonBlockedByClient)` เพื่อเร่งความเร็วการเรนเดอร์ Next.js ขึ้น 3–5 เท่า
  * **Hydration & Lazy-Load Sequence:**
    1. `page.Navigate(url)` (Timeout 20s)
    2. `page.WaitLoad()`
    3. `page.WaitRequestIdle(500*time.Millisecond, nil, nil)` (Timeout 5s)
    4. `time.Sleep(cfg.JSRenderWaitMs)`
    5. หาก `cfg.AutoScroll == true`: วน JS `window.scrollTo(0, document.body.scrollHeight)` แล้วรอ `600ms` **ไม่เกิน 5 รอบจน `scrollHeight` คงที่** (amendment รอบ 2: รอบเดียวพลาด lazy-load) ภายใน render deadline
    6. ดึง `page.HTML()` แล้วเรียก `defer page.Close()` ทันที
* **Gotcha (rod v0.116.2):** `HijackRouter.Run()` เป็น **blocking event pump** (คืนเมื่อ ctx จบ/Stop เท่านั้น) ต้องเรียกด้วย `go router.Run()` แบบที่เทสต์/ตัวอย่างของ rod ทำทั้งหมด — เรียก inline จะทำให้ Render ค้างจน ctx ตายแล้ว Navigate ได้ `context deadline exceeded` (เคยทำให้ smoke ค้าง 91s); เทสต์ `TestRendererRunPumpIsAsync` กัน regression แบบ offline
  * **Hybrid Mode Logic:** ลองดึงด้วย `FastHTTP` ก่อน หาก HTML มี SPA container — `<div id="__next">`, `<div id="root">`, `<div id="__nuxt">`, `<div id="___gatsby">` หรือ `<div id="app">` — และจำนวน `<a href>` ที่ไม่ใช่ placeholder (`href="#"`, href ว่าง, หรือ `javascript:`) ภายใน `<main>`/`<article>` (ถ้าหน้าไม่มี `<main>`/`<article>` ให้นับทั้งหน้า) น้อยกว่า 5 ให้ส่งหน้านั้นไปเรนเดอร์ซ้ำด้วย `go-rod` อัตโนมัติ (threshold 5 คงที่ตาม B21; amendment C ของ Arena รอบ 2)

### 2.4 Smart Link Extractor (`internal/crawler/extractor.go`)
ใช้ `goquery.NewDocumentFromReader` วิเคราะห์ HTML:
* เช็ก `<base href="...">` เพื่อใช้เป็น Base URL หากมี
* วนอ่านทุก `a[href]`:
  * แปลง Relative URL เป็น Absolute URL
  * ข้ามโปรโตคอลที่ไม่ใช่ `http` / `https`
  * เทียบ `ExtractRootDomain(targetHost)` กับ `sourceRootDomain`:
    * **เท่ากัน:** เก็บเป็น `InternalLink`
    * **ไม่เท่ากัน:** เก็บเป็น `OutboundLink` (เช็กกับ `ExcludeSocial` list เช่น `facebook.com`, `fb.com`, `youtube.com`, `youtu.be`, `x.com`, `twitter.com`, `instagram.com`, `tiktok.com`, `line.me`, `lin.ee`, `linkedin.com`, `pinterest.com`)
  * **Link Placement Classifier:** ไล่ตรวจสอบ Parent Nodes (`a.Parents()`)
    * หากอยู่ใน `<header>`, `<footer>`, `<nav>`, `<aside>` หรือ class/id ตรง BOILERPLATE rule -> `BOILERPLATE`; หากอยู่ใน `<article>`, `<main>` หรือ class/id ตรง CONTENT rule -> `CONTENT`; อื่นๆ -> `UNKNOWN`; BOILERPLATE ชนะเมื่อชนกัน
    * **กติกา tokenize (amendment B ของ Arena รอบ 2):** แยกค่า `class`/`id` ด้วยช่องว่างเป็น token แล้วแยก `-` เป็น parts (case-insensitive):
      * BOILERPLATE keywords (`header|footer|sidebar|widget|menu|navbar|breadcrumb|comment`) จับเมื่อ **part ของ token เท่ากับ keyword**
      * CONTENT keywords (`entry-content|post-content|article-body`) จับเมื่อเป็น **parts ติดกัน** ของ token (`wp-block-post-content` → ตรง `post-content`); `prose` จับเมื่อมี part เท่ากับ `prose` (ครอบ `prose-slate`)
      * คำเดี่ยว `content` จับ**เฉพาะ token ทั้ง token == `content`** (ดังนั้น `align-content-center` ไม่ทำให้เป็น CONTENT)
      * **Carve-out page builder:** token ที่สอง parts แรกเป็น `elementor`,`widget` (ครอบ `elementor-widget` และ `elementor-widget-*`) ไม่นำ part `widget` มาตัดสิน BOILERPLATE — parts อื่นใน token เดียวกัน (`nav`,`menu`) ยังจับตามปกติ (`elementor-widget-nav-menu` → BOILERPLATE; `elementor-widget-text-editor` → UNKNOWN)
  * **LinkType:** ตรวจ `rel` attribute หากมี `nofollow`, `sponsored`, หรือ `ugc` -> `"nofollow"` มิฉะนั้น -> `"dofollow"`
  * **AnchorText:** ดึง `strings.TrimSpace(a.Text())` หากว่างให้เช็ก `img[alt]` หรือ `aria-label` หรือ `title` หากยังว่างให้ใส่ `"[Image/No Anchor]"` (ตัดความยาวไม่เกิน 150 ตัวอักษร)
  * **ContextText (amendment H):** เก็บข้อความรอบลิงก์ ~200 ตัวอักษรจาก block parent ที่ใกล้ที่สุด (p/li/td/div ที่มีข้อความ) ตัดขอบคำ; ใช้ตอบ "ทำไมเขาลิงก์" และร่าง pitch แทนลิงก์; ว่างได้ถ้าไม่มีข้อความรอบ

### 2.5 HTTP Status Checker (`internal/checker/status.go`)
* ใช้ `http.Client` แยก Timeout = `10s`, Custom `CheckRedirect` (ติดตามสูงสุด 5 hops และบันทึก `FinalURL`; map สถานะจาก response สุดท้าย ติด `REDIRECT` เฉพาะเมื่อชนเพดาน 5 hops)
* ตั้ง Header **ครบชุดแบบเบราว์เซอร์จริง** ทุกคำขอ HTTP ธรรมดา (fetcher, status checker, discovery): `User-Agent` Chrome/Windows ปัจจุบัน, `Accept: text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8`, `Accept-Language: th-TH,th;q=0.9,en-US;q=0.8,en;q=0.7`, `Sec-Fetch-Dest: document`, `Sec-Fetch-Mode: navigate`, `Sec-Fetch-Site: none`, `Sec-Fetch-User: ?1`, `Upgrade-Insecure-Requests: 1` + `sec-ch-ua` ที่ตรงรุ่น — ใช้ helper เดียวร่วมกัน ห้ามกระจาย literal (amendment รอบ 3)
* **TLS fingerprint (amendment E):** ใช้ transport ที่ปลอม handshake แบบ Chrome (`refraction-networking/utls`, pure Go) เป็นค่าเริ่มต้นของ fetcher/status checker; ถ้า dial ล้มให้ fallback เป็น transport มาตรฐานอัตโนมัติและ log หนึ่งครั้ง; ฉีด transport สำหรับเทสต์ได้
* **Challenge fallback (amendment F):** โหมดเริ่มต้น = `HYBRID`; เจอ 403/429/503 หรือ body หน้าด่าน ("Just a moment...", "Checking your browser", `cf-chl-`, `cf-mitigated`) แม้ได้ 200 → ส่ง URL นั้นเข้าคิว rod หนึ่งครั้ง; ยังเป็นหน้าด่านหลัง render → `BLOCKED_WAF`; โหมด `FAST_HTTP` ไม่ fallback แต่ต้อง label เป็น `BLOCKED_WAF` ห้ามเป็น `BROKEN_404`
* **Parked / soft-404 / hijack flags (amendment I):** หลังได้ 200 ให้ตรวจ markers ของหน้า parked ("domain is for sale", "buy this domain", "parked free", sedo/afternic/parkingcrew), soft-404 (title/body บอก not found หรือ body เล็กผิดปกติ) และ hijack (chain จบที่ home/parking ของ root อื่นหรือเนื้อหาเปลี่ยน niche ชัดจาก anchor) → ตั้ง `flags` comma-list; **ไม่เปลี่ยน status** (ยัง ACTIVE_200) แต่ UI/export ต้องแสดง flag และ filter "exclude parked" ได้
* **ลำดับการเช็ก:**
  1. ยิง `HEAD` ก่อน หากได้ `405`, `403`, หรือ `501` ให้ยิงซ้ำด้วย `GET` (อ่านเฉพาะ 32KB แรกแล้วปิด Body ทันทีเพื่อประหยัด Bandwidth)
  2. **Mapping ผลลัพธ์:**
     * `200..299` -> `ACTIVE_200`
     * `404`, `410` -> `BROKEN_404`
     * `403`, `429`, `503` -> `BLOCKED_WAF` *(ห้ามสรุปว่าเสีย!)*
     * `500`, `502`, `504` -> `SERVER_5XX`
     * `context.DeadlineExceeded` / `net.Error.Timeout()` -> ลองซ้ำ 1 ครั้ง หากยังไม่ได้ -> `TIMEOUT`
     * `*net.DNSError` (`IsNotFound` / `no such host`) -> **Retry 2 รอบ (ห่างกัน 1.5s)** + เช็กซ้ำด้วย `net.LookupNS(rootDomain)` หากไม่พบ NS จริง -> `DEAD_DOMAIN`

### 2.6 RDAP & Whois Availability Checker (`internal/checker/whois.go`)
* รันเฉพาะโดเมนที่สถานะเป็น `DEAD_DOMAIN` และ **ไม่มี cache หรือ `checked_at` เก่ากว่า 24 ชม. ใน `domain_intel_cache`** (ถ้า cache ยังสดให้ใช้ผลเดิม ห้ามยิงซ้ำ)
* ใช้ Rate Limiter `rate.NewLimiter(rate.Every(1200*time.Millisecond), 1)` กันโดนแบน
* ฟังก์ชันเช็กต้องเรียกได้อิสระ: pipeline ยิงเฉพาะ `DEAD_DOMAIN` แต่ `RecheckLinks` ยิงได้กับทุกแถวที่ผู้ใช้เลือก (ห้าม hard-code gate `DEAD_DOMAIN` ไว้ใน `whois.go`)
* **2-Tier Verification (แก้ปัญหา `.th` False Positive):**
  1. **ตรวจสอบกลุ่ม TLD ที่รองรับ RDAP:** ใช้รายการ TLD ที่ฝัง (embed) เป็น snapshot จาก IANA RDAP Bootstrap ใน `rdap_bootstrap.go` (ไม่โหลดสดตอน runtime; รายการข้างล่างเป็นตัวอย่าง ไม่ใช่ allowlist ทั้งชุด) (`.com`, `.net`, `.org`, `.info`, `.biz`, `.io`, `.dev`, `.app`, `.co`, `.ai`, `.me`, ฯลฯ)
     * หาก TLD รองรับ -> ยิง `GET https://rdap.org/domain/{rootDomain}`
     * HTTP `200` -> `TAKEN`
     * HTTP `404` -> `AVAILABLE` **เฉพาะเมื่อ TLD อยู่ใน allowlist และลิงก์เป็น `DEAD_DOMAIN` ที่ผ่าน retry 2 รอบ + `net.LookupNS` ยืนยันแล้ว**
     * HTTP `429` / `5xx` -> `MANUAL_CHECK`
  2. **หาก TLD ไม่รองรับ RDAP (เช่น `.th`, `.co.th`, `.in.th`, `.or.th`, `.ac.th`):**
     * หมายเหตุผลตรวจจริง 11 ธ.ค. 2026: snapshot IANA bootstrap (`data.iana.org/rdap/dns.json`, publication 2026-12-02) **มี `th` แล้ว** (rdap.thains.co.th) และ **ไม่มี `io`/`co`/`me`** — รายการตัวอย่างในย่อหน้าบนไม่ใช่ allowlist; ถึงอย่างนั้นนโยบายสินค้ายังบังคับให้ตระกูล `.th` ไป TCP WHOIS ก่อนเสมอ (เช็ก `IsThFamily` ก่อน allowlist) เพราะความแม่นของ thnic สำคัญกว่าความสะดวก และกัน false `AVAILABLE`
     * Fallback ไปเรียก Raw TCP Whois (`github.com/likexian/whois`) ไปที่ `whois.thnic.co.th` (สำหรับ `.th`)
     * เช็ก Keyword ใน Response: หากพบ `"No match"` / `"NOT FOUND"` / `"No entries found"` -> `AVAILABLE`
     * หากพบ `"Domain Name:"` / `"Registrar:"` / `"Tech Contact:"` -> `TAKEN`
     * หาก Timeout หรือ Response คลุมเครือ -> `MANUAL_CHECK` (ปลอดภัยไว้ก่อน ห้ามเดามั่ว!)
* **Domain score แบบอธิบายเหตุผล (amendment J):** คำนวณใน checker pipeline finalize หลัง domain/wayback checks **ทุกแถว** (แถวไม่มี wayback/availability ยังได้คะแนนจากสัญญาณที่เหลือ ห้าม panic บนค่าว่าง): base 50; wayback first-seen age ≥5 ปี +15 / ≥10 ปี +20; เดือนที่มี snapshot ≥24 +10 / ≥60 +15; inbound ใน job เดียวกัน root เดียวกัน ≥5 +10 / ≥20 +15; anchor/context ชน spam word list (`casino, slot, พนัน, บาคาร่า, loan, เงินกู้, pharmacy, viagra, replica, escort`) −20; flags parked/soft404/hijack −25 ต่อ flag (cap −50); availability AVAILABLE +10 / MANUAL_CHECK −5 / TAKEN และค่าอื่น 0; clamp 0–100; `score_reasons` เป็น semicolon list ของทุกปัจจัยพร้อมค่า เช่น `age=12y;months=41;injob=7;anchor=clean;flags=none;avail=AVAILABLE` — เป็นคะแนน corpus-based ของเราเอง **ไม่ใช่ DR/DA ห้ามเรียกแบบนั้น**

### 2.7 Wayback Machine Enrichment (`internal/checker/wayback.go`)
* ทำงานแบบ Async Queue แยก (Concurrency = `1`, Delay = `1500ms`, Timeout = `12s`)
* รันเฉพาะโดเมนที่เป็น `AVAILABLE` หรือ `DEAD_DOMAIN`
* ยิงไปที่: `https://web.archive.org/cdx/search/cdx?url={rootDomain}&matchType=domain&output=json&fl=timestamp&collapse=timestamp:6&limit=100`
* `matchType=domain` รวม snapshot ของโดเมนและทุก subdomain (www/หน้าลึก); FirstSeen และ WaybackSnapshots ยังคำนวณจาก query เดียวกันตาม B13 (amendment A ของ Arena รอบ 2)
* ดึง Row แรกหลัง Header แปลง Timestamp (`YYYYMMDDhhmmss`) เป็น `YYYY-MM-DD` (`WaybackFirstSeen`) และนับจำนวนเดือนที่มีการเก็บ Snapshot (`WaybackSnapshots` = จำนวนเดือน 0–100 ไม่ใช่จำนวน snapshot; UI/export ต้องติด label "เดือนที่มี snapshot (สูงสุด 100)")
* หาก Wayback ล่มหรือ Timeout ให้ข้ามอย่างสงบ (Graceful Degradation) ไม่กระทบ Job หลัก **แต่ต้อง log Warn หนึ่งบรรทัดพร้อม root+error** (ไม่งั้นผู้ใช้ไม่รู้ว่าทำไม enrichment หาย)

### 2.8 Multi-Sheet Excel Exporter (`internal/exporter/excel.go`)
ใช้ `excelize/v2` ดึงข้อมูลจาก SQLite โดยตรงแล้วสร้างไฟล์ `.xlsx` ที่มี **3 ชีตจัดแต่งพร้อมใช้งาน**:
1. **`Available_Domains`** (สีแท็บเขียว): คัดเฉพาะ `domain_availability = 'AVAILABLE'` พร้อมคอลัมน์ลิงก์กดเปิด Wayback Machine (`https://web.archive.org/web/*/{domain}`) และ Ahrefs Free Checker
2. **`Broken_Links_404`** (สีแท็บส้ม): คัดเฉพาะ `status = 'BROKEN_404'` เรียงตาม `placement = 'CONTENT'` ขึ้นก่อน
3. **`All_Outbound_Links`** (สีแท็บน้ำเงิน): ลิงก์ขาออกทั้งหมดพร้อม Header สีเข้ม, Freeze Top Row, Auto-Filter และปรับความกว้างคอลัมน์อัตโนมัติ
