# 09 — Research: คู่แข่งมีอะไร เราควรเพิ่มอะไร

ค้นจริงเมื่อ 11 ธ.ค. 2026 (แหล่งท้ายไฟล์) เพื่อตอบ "โปรแกรมดูไม่มีอะไร ควรเพิ่มอะไร"
หลัก: เพิ่มสิ่งที่ **แก้ pain ที่ผู้ใช้บ่นจริง** และ **ข้อมูลเรามีอยู่แล้วหรือหาได้ฟรี** ไม่ลอกฟีเจอร์ที่ต้องซื้อข้อมูลแพงโดยไม่มี key

---

## 1. ตลาดโดเมนหมดอายุ: เขาขายอะไรกัน

| Tool | จุดขายหลัก | สิ่งที่ผู้ใช้พึ่งจริง |
| :-- | :-- | :-- |
| SpamZilla | SZ Score 1–100 (ต่ำ=สะอาด) + spam word list + ประวัติ archive | TF/CF, DR/RD, age, active history, redirects, parked pages; แถบคะแนน Super Clean 0–5 … Questionable 20+ |
| DomCop | 90+ คอลัมน์ + saved search + email digest | TF:CF ratio, Spam Score, anchor keyword search, listing type/price, Estibot |
| ExpiredDomains.net | ลิสต์ฟรี 669 TLD + regex filter + watchlist 20,000 | counts + archive birth date; **ไม่มี spam score**; **แบน script/bot ชัดเจน** |
| Park.io / DropCatch / GoDaddy | backorder/auction | ราคา/วันที่; GoDaddy เพิ่ม TF/CF/RD ใน dashboard |

**เกณฑ์ที่คนทำจริงใช้กัน (จากหลายแหล่ง):** RD ≥ 20 เพื่อคัด / ≥ 50 เพื่อซื้อ; TF ≥ 10–20; TF:CF ≥ 0.3 (ชอบ ≥ 0.5); Moz Spam Score < 10%; Wayback แรก ≥ 5 ปีและไม่มีช่องว่างหลายปี; อัตราส่วน backlink:RD ปกติ 10–30× (1,000× = footer spam); ล็อก TLD .com/.net/.org

**ข้อบ่นที่เจอบ่อย (สำคัญกว่าฟีเจอร์):**
1. **ข้อมูลค้าง** — ลิสต์เป็น "ภาพถ่าย" ไม่ใช่ feed; โดเมนที่โชว์ว่างมักถูกจดกลับแล้ว
2. **spam score พลาด domain ที่ฟอกประวัติ** (spam 2022 ลบ link 2024 → คะแนนสะอาด) และ topical relevance ไม่ถูกให้คะแนน
3. **word list ทื่อ** — brand words โดน flag; domain โดน flag แล้วคะแนนหายทั้งแถว
4. **counts ≠ คุณภาพ** — แยก 40 editorial links ออกจาก 40 directory leftovers ไม่ได้
5. **ของดีบนลิสต์ฟรีโดน bids ภายในชั่วโมง**
6. **ไม่มี API** (SpamZilla/DomCop), ExpiredDomains.net แบน bot, credit system จำกัด volume
7. **ccTLD coverage หาย** — zone ไม่ public + registry throttle WHOIS/RDAP (.shop/.ph ถูกถอด, IDN ไม่รองรับ)
8. UI เก่า/หนาแน่น, Windows-only + ต้อง proxy (Domain Hunter Gatherer)

**ช่องว่างที่แทบไม่มีใครทำดี:** ค้น **เนื้อหา** ใน Wayback (ไม่ใช่แค่วันที่), filter ภาษาของ archive, exclude redirect/parked, มุมมอง "content เปลี่ยนจริง" แบบ dedupe snapshot, **คะแนนแบบอธิบายเหตุผลได้**, word list ที่ผู้ใช้เติมเอง, คะแนนไม่ gate หลัง RD threshold, API/webhook จริง, **เช็กว่างซ้ำ ณ ตอนที่กดซื้อ**

---

## 2. เทียบกับเรา (มีแล้ว / ไม่มี / ทำได้ฟรี)

| ความสามารถ | คู่แข่ง | เราวันนี้ | เพิ่มได้ไหม |
| :-- | :-- | :-- | :-- |
| เช็กว่างยืนยัน authoritative + `.th` TCP WHOIS | ส่วนใหญ่ถอด ccTLD | **มีแล้ว** (จุดแข็งที่ควรขาย) | — |
| Wayback first-seen + เดือนที่มี snapshot | มี (age/active history) | มีแล้ว | — |
| แยก editorial vs template links | ทำไม่ได้จาก counts | **มีแล้ว** (`placement`) | — |
| anchor text + rel | บาง tool มี | มีแล้ว | — |
| คะแนน spam/quality | มีแต่ทื่อ/ปิดเหตุผล | ไม่มี | **ทำได้ฟรี** จาก placement ratio + anchor spam words + wayback gaps + corpus inbound (label ตรงๆ ว่า corpus-based) |
| word list ผู้ใช้เติมเอง | SpamZilla วางแผน | ไม่มี | **ทำได้ฟรี** (config + filter) |
| เช็กว่างซ้ำ ณ ตอนกด | ไม่มีใครทำดี | มี Recheck แต่ยังใช้ cache 24 ชม. | **ทำได้ฟรี**: ปุ่ม "force fresh" ข้าม cache เฉพาะการกดซื้อ |
| parked/redirect exclusion | บาง tool มี flag | ยังไม่มี | **ทำได้ฟรี**: marker ของ parking pages + redirect chain ที่จบที่ parking |
| BL:RD shape check | คนทำมือ | ยังไม่มี | **ทำได้ฟรี** เมื่อมี ledger ข้าม job (08 ข้อ 3) |
| ค้นเนื้อหา Wayback | แทบไม่มี | ยังไม่มี (มี CDX dates) | **ทำได้ฟรี**: ดึง snapshot text แล้ว keyword search (rate-limit 1 queue) |
| watchlist + saved filter + "only new" | มี (บางเจ้าไม่มี email) | ยังไม่มี | ทำได้ (SQLite table + diff) |
| export CSV / API / webhook | แทบไม่มี API | มี xlsx/json | **ทำได้ฟรี**: CSV + local HTTP API/webhook = จุดขายสาย automation |
| DR/DA/TF/CF จริง | ต้องซื้อ/ต่อ key | ไม่มี | ทำได้เฉพาะผ่าน **key ผู้ใช้เอง** (Phase 2) อย่าสัญญาของฟรี |
| ลิสต์โดเมนหลุดจองทั้งตลาด | มี (zone feeds) | **ไม่มี** (เราสแกนจากเว็บเป้าหมาย) | ไม่ใช่ทางเรา: ต้องซื้อ feed (WhoisFreaks ฯลฯ) — อยู่นอก MVP โดยตั้งใจ |

---

## 3. Backlog เรียงตามความคุ้ม (แรง → ผล)

1. **Force-fresh availability ณ ตอนกดซื้อ/กด export** (แรงน้อย) — แก้ข้อบ่น #1 ตรงๆ; ข้าม cache เฉพาะ action นี้, แสดง `checked_at`
2. **Quality score แบบอธิบายเหตุผล** (แรงกลาง) — 3–5 เหตุผลอ่านได้: placement ratio, anchor spam hits (word list ผู้ใช้เติมได้), wayback gap/age, corpus inbound, parked/redirect flag; **ไม่เรียก DR/DA**
3. **Parked/redirect exclusion flag** (แรงน้อย) — marker list + chain ปลายทาง; filter "exclude parked"
4. **CSV export + local API/webhook** (แรงกลาง) — สาย automation ที่คู่แข่งไม่มี; webhook ยิงเมื่อ job จบ/พบ AVAILABLE ใหม่
5. **Wayback content search** (แรงกลาง) — ค้น keyword ใน snapshot เก่าของโดเมนตาย (queue 1, delay 1.5s) →Differentiator จริง
6. **Watchlist + saved filters + only-new diff** (แรงกลาง) — ต่อยอด ledger ใน 08
7. **BL:RD shape + ledger ข้าม job** (แรงกลาง) — ต้อง amendment ตาราง `domain_ledger`
8. **Enrichment ผ่าน key ผู้ใช้** (Phase 2) — DataForSEO/Moz/Majestic; แสดงเป็นคอลัมน์ optional พร้อม label แหล่ง
9. **Scheduler + email/Line digest** (Phase 2) — ต่อยอด webhook

สิ่งที่ไม่ทำ: scrape ExpiredDomains.net (แบนชัด), สัญญา DR/DA ฟรี, ลอก SZ Score แบบปิดเหตุผล, ซื้อ zone feed โดยไม่มีผู้ใช้ขอ

---

## 4. แหล่งที่อ่านจริง

* expireddomains.net (+ /faq, /help, /dev, บทความ watchlist)
* spamzilla.io FAQ (ผ่าน Wayback: filters, SZ Score, metrics, API, backlinks miner)
* domcop.com (filters, pricing, compare pages)
* park.io (+ blog park-io-api, /support, /pricing)
* expireddomainslist.net (reviews + pipeline articles), karmadomains.mataroa.blog, rocketpbn.com, seodomain.io, esidehustles.com, marketingmonster.io
* domainnamewire.com (GoDaddy metrics)
* ข้อควรระวัง: ตัวเลข vendor (จำนวน filter/โดเมนต่อวัน) เป็น marketing; expired.biz ขัดแย้งกับหน้า official → ไม่ใช้ตัวเลขจากที่นั่น; DropCatch อ่านไม่ได้ (SPA) → ระบุเป็น inferred

(ส่วน workflow broken-link building จะเติมเมื่อผลค้นที่สองลง — ดู §5)

## 5. Workflow broken-link building: คนทำจริงทำมือตรงไหน

ลำดับงานจริง (Ahrefs/Semrush/Screaming Frog/BuzzStream/SEJ/Backlynk):
1. หา dead targets (404 ที่ยังมีคนลิงก์ / ลิงก์เสียออกนอกบน resource pages) — ** automate ได้ **
2. เช็กซ้ำด้วยตา: เปิด 403/429 ใน browser Logged-out; ถ้าโหลดได้ = ไม่เสีย — ** ทำมือทุกคน **
3. คัด prospect: dofollow, DR/traffic ขั้นต่ำ, หนึ่งลิงก์ต่อหน้า, เช็กความสดของโพสต์ด้วยตา — ** ครึ่งมือ **
4. reconstruct ว่าหน้าตายเคยเป็นอะไร: Wayback + อ่าน anchor/ข้อความรอบลิงก์ — ** ทำมือทุก guide; ไม่มี tool แนะนำ replacement **
5. จับคู่/สร้างเนื้อหาแทน — ทำมือ
6. หา contact จริง (editor ไม่ใช่ info@): Hunter/Snov/LinkedIn — ครึ่งมือ
7. ส่ง/ตาม/track/ยืนยันว่าลิงก์ยังอยู่หลัง months — ** มีแค่ใน CRM (BuzzStream/Pitchbox); SEO tools ไม่ทำ **

**pain ที่ตรงกับเราโดยตรง:**
* **false positive จาก bot block** — 403/405/429 โดนเหมาว่าเสีย; คำเตือนชัด "อย่า bulk-unlink บน 403" → **เราแก้แล้ว** (`BLOCKED_WAF` แยก + retry + headless fallback รอบ 3)
* **ไม่มี context "ทำไมเขาลิงก์"** — Ahrefs มี surrounding text แต่ไม่มี tool แนะนำ replacement → เราเก็บ anchor แล้ว; **เพิ่มข้อความรอบลิงก์ตอน extract** จะทำให้ pitch มีเหตุผล (แรงน้อย, ต้อง amendment คอลัมน์)
* **ไม่มี outreach tracking ใน SEO tools** — ทีมทำ sheet เอง 14 คอลัมน์ (domain, page, broken url, status, contact, topic, replacement, sent/replied, live url, rel, canonical…) → **CRM-lite ในตัวคือช่องว่างจริง** (แรงกลาง, ตารางใหม่)
* **soft 404 / โดเมนตายถูกจดกลับเป็น spam** — 200 แต่ redirect เข้า home/parking ผ่านเช็กทื่อ → เรา มี FinalURL + parking markers (ข้อ 3 backlog) ต่อเป็น flag "soft404/hijack" (แรงกลาง)
* **post-placement drift** — ไม่มี tool ยืนยันว่าลิงก์ที่ยังอยู่เดือนถัดไป; ต้อง re-crawl → ต่อยอด scheduler + watchlist (Phase 2)
* **yield ต่ำเป็นธรรมชาติ** — 20 prospects → 2–3 ลิงก์; อย่าขายว่าเครื่องมือทำให้ reply สูงขึ้น; ขายว่า **ลดเวลาคัด/ลด false positive**

ตัวเลขบริบท: Ahrefs link-rot study — 66.5% ของลิงก์ไป 2.06M เว็บตั้งแต่ 2013 เน่าแล้ว; สาเหตุ lost split: dropped 47.7% / removed 34.2% / crawl error 6.45% / redirect 5.99% / 404 4.11% → ป้าย "broken" เป็นถังผสม ต้องแยกสาเหตุ (เราแยกได้บางส่วนแล้ว: dropped vs removed vs blocked)

**เพิ่มเข้า backlog (ต่อจาก §3):**
10. **Context text รอบลิงก์** ตอน extract (~200 ตัวอักษรของ parent block) + แสดงใน drawer/ export → pitch มีเหตุผล (แรงน้อย–กลาง, amendment คอลัมน์ `context_text`)
11. **Soft-404 / hijack flag** — 200 แต่ chain จบที่ home/parking หรือ title/body เล็กผิดปกติ → flag แยกจาก ACTIVE_200 (แรงกลาง)
12. **Outreach CRM-lite** — ตาราง `outreach` 14 คอลัมน์ตาม sheet ที่ทีมทำมือ + status sent/replied/live + ปุ่ม mailto/CSV (แรงกลาง, amendment ตาราง)
13. **One-link-per-source-page toggle + dofollow-only preset** (แรงน้อย) — ตรงเกณฑ์คัด prospect ที่คนทำมือ
14. **Post-placement monitor** — watchlist ของลิงก์ที่ earned แล้ว recheck ตามกำหนด (Phase 2 ต่อยอด scheduler)

## 6. แหล่ง workflow ที่อ่านจริง

help.ahrefs.com (broken outbound / site audit / export), ahrefs.com academy+blog+broken-link-checker+link-rot-study, blog.linkforce.io, backlynk.io, semrush.com blog+KB (broken backlinks / indexed pages / backlink gap), howtosemrush.com, smartseoservice.com, flyingvgroup.com, seiq.learnworlds.com, henrydalziel.com, screamingfrog.club, flyn.to, snov.io, Chrome Web Store (Check My Links), check-broken-link.com, brokenlinkcheck.com, buzzstream.com (blog+outreach+statistics), pitchbox.com, pilotdeck.co, searchenginejournal.com, seo-hacker.com, munro.agency, cultureddigital.co.uk, jnkplugins.com
*ข้อควรระวัง:* ตัวเลข 18%/73.2% และ Aira ranking มา secondhand; Ahrefs tier gating เป็น inference ของ blog; screamingfrog.co.uk ตอบ 403 กับ fetcher ของเรา (ตัวอย่างสดของ false-positive problem)