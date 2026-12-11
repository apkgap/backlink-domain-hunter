# 07 — Swarm & Arena Multi-Agent Execution Playbook

คู่มือการสั่งงาน AI Coding Agents (เช่น Claude Code, Antigravity, Cursor, Cline, Crush CLI) ด้วยสถาปัตยกรรม **Swarm (แบ่ง Sub-Agent สร้างงานละเอียด)** ผสานกับ **Arena (รุมโต้แย้งและตรวจสอบคุณภาพโค้ด)**

---

## 1. ทำไมต้องใช้ Swarm + Arena ร่วมกัน?

* **ปัญหาของการสั่ง AI ตัวเดียวเขียนทั้งโปรเจกต์:** บริบท (Context) ยาวเกินไปจน AI ลืมรายละเอียด Edge Cases, เขียนลวกๆ ข้ามการจัดการ Error, หรือทำไฟล์ชนกัน
* **บทบาทของ Swarm (Parallel Builders):** แตกงานออกเป็น 6 โมดูลที่มีขอบเขตไฟล์ชัดเจน (Strict File Ownership) ให้ Sub-Agent แต่ละตัวโฟกัสเฉพาะความเชี่ยวชาญของตัวเอง (เช่น ตัวหนึ่งเชี่ยวชาญ `go-rod` โดยเฉพาะ อีกตัวเชี่ยวชาญ RDAP/Whois โดยเฉพาะ) พร้อมเขียน Unit Test กำกับทุกตัว
* **บทบาทของ Arena (Adversarial Critics + Judge):** แทนที่จะเชื่อโค้ดที่ Sub-Agent เขียนทันที ให้ส่งโค้ดเข้าสู่ **"สนามประลอง (Arena)"** ที่มี Critic Agents 4 บทบาทคอยจ้องจับผิดจากคนละมุม (Concurrency, SEO/Anti-Bot, Wails/Next.js Integration, Code Quality) แล้วให้ **Chief Judge** ตัดสินข้อขัดแย้งและสรุปรายการแก้ (Patch List) ส่งกลับไปให้ Swarm แก้จนผ่านเกณฑ์

---

## 2. แผนผังการทำงาน (Swarm -> Arena Loop)

```text
[Step 0: Contract Freeze]
  Orchestrator ล็อกไฟล์ `03-contracts-and-database-schema.md`
  และให้ Agent-1 สร้างโครงโปรเจกต์ + `internal/models/types.go` (ส่วน `frontend/src/lib/types.ts` เป็นของ Agent-6 เท่านั้น ดู §3)
                |
                v
[Step 1: SWARM PHASE — แบ่งงานขนาน (Parallel / Wave Execution)]
  +-------------------------------------------------------------------+
  | Wave 1 (Core Foundation):                                         |
  |   -> Agent-1: Foundation, SQLite WAL Repo, Logger                 |
  +-------------------------------------------------------------------+
  | Wave 2 (Parallel Core Engines — รันพร้อมกันได้ ไม่ทับไฟล์กัน):       |
  |   -> Agent-2: Discovery, Sitemap, URL Normalizer, Extractor       |
  |   -> Agent-3: go-rod JS Renderer & Browser Lifecycle              |
  |   -> Agent-4: HTTP Checker, RDAP/Whois (.th safe), Wayback CDX    |
  +-------------------------------------------------------------------+
  | Wave 3 (Integration & UI — รันพร้อมกันได้):                        |
  |   -> Agent-5: app.go Orchestrator, Event Throttler, Excel/JSON    |
  |   -> Agent-6: Next.js Static Export UI, Zustand, Wails Bridge     |
  +-------------------------------------------------------------------+
                |
                v
[Step 2: ARENA PHASE — รุมตรวจสอบและโต้แย้งโครงสร้างโค้ด]
  ส่ง Codebase ทั้งหมดเข้า Arena (4 Critics ทำงานพร้อมกันแบบอิสระ):
    -> Critic-1: Go Concurrency, Memory & SQLite Auditor
    -> Critic-2: SEO, Crawling, .th Whois & Anti-Bot Realist
    -> Critic-3: Wails v2 + Next.js Static Export & Windows Auditor
    -> Critic-4: Architecture, Clean Code & Test Coverage Reviewer
                |
                v
[Step 3: JUDGE ARBITRATION — ตัดสินและจัดลำดับแก้]
    -> Arena Chief Judge อ่านรายงาน Critic ทั้ง 4 ฉบับ
    -> ตัดประเด็นซ้ำ/โต้แย้งกันออก -> สรุปเป็น Patch Matrix:
       * [P0 Blocker] ต้องแก้ทันที (Race condition, False AVAILABLE, Build พัง)
       * [P1 High] ควรแก้ในรอบนี้ (UX ค้าง, Timeout ไม่เหมาะสม)
       * [P2 Nice-to-have] เก็บไว้ Phase 2
                |
                v
[Step 4: TARGETED SWARM PATCH & RE-VERIFY]
  ส่งรายการ P0/P1 กลับให้ Sub-Agent เจ้าของไฟล์แก้ไข
  -> รัน `go test -race ./...` + `npm run build` + `wails build`
  -> จบ Loop เมื่อ Judge ยืนยัน P0 = 0
```

---

## 3. ตารางแบ่งกรรมสิทธิ์ไฟล์ของ Swarm (File Ownership Matrix)
**กฎสำคัญ:** Sub-Agent แต่ละตัวมีสิทธิ์สร้าง/แก้ไข **เฉพาะไฟล์ในคอลัมน์ของตัวเองเท่านั้น** เพื่อป้องกันการเขียนทับกันเมื่อรันแบบ Parallel

**Protocol `go.mod`:** `go.mod`/`go.sum` เป็นของ Agent-1 คนเดียว ให้ Agent-1 ประกาศ dependency ทั้งชุดของ `04` §1 (รวม `wails/v2`) ด้วย `go get` จริงตั้งแต่ต้น และ **ห้ามใครรัน `go mod tidy` ก่อน milestone สุดท้าย** เพราะจะตัด dependency ที่ประกาศไว้แต่ยังไม่มีคน import ทิ้ง ทำให้ build ของ wave ถัดไปพัง; dependency ใหม่ที่นอก `04` §1 ต้องผ่าน Arena decision แล้วให้ Agent-1 ลงเท่านั้น

| Sub-Agent | ไฟล์ที่รับผิดชอบ (Exclusive Ownership) | ไฟล์ที่อ่านได้อย่างเดียว (Read-Only) |
| :--- | :--- | :--- |
| **Agent-1: Foundation** | `main.go`, `wails.json`, `go.mod`, `internal/models/*`, `internal/storage/*`, `internal/logger/*` | `docs/03-*` |
| **Agent-2: Crawler Core** | `internal/crawler/urlutil.go`, `sitemap.go`, `extractor.go`, `engine.go`, `fetcher_http.go` (+ `*_test.go`) | `internal/models/*`, `internal/storage/*` |
| **Agent-3: JS Renderer** | `internal/crawler/renderer.go`, `browser_manager.go` (+ `*_test.go`) | `internal/models/*`, `internal/crawler/engine.go` |
| **Agent-4: Intelligence** | `internal/checker/status.go`, `whois.go`, `rdap_bootstrap.go`, `wayback.go`, `pipeline.go` (+ `*_test.go`) | `internal/models/*`, `internal/storage/*` |
| **Agent-5: Bridge & Export** | `app.go`, `internal/events/broadcaster.go`, `internal/exporter/excel.go`, `json.go` (+ `*_test.go`) | `internal/*` |
| **Agent-6: Next.js UI** | `frontend/**` (ทุกไฟล์ในโฟลเดอร์ `frontend` ยกเว้นไฟล์ที่ Wails Auto-gen) | `docs/03-*`, `docs/05-*`, `app.go` |

---

## 4. กฎการให้คะแนนและการโต้แย้งใน Arena (Arena Rules of Engagement)

1. **ห้ามชมเชยเกินจริง (No Sycophancy):** Critic Agents ต้องเริ่มจากการสมมติว่าโค้ดมีจุดอ่อนที่ซ่อนอยู่ และต้องระบุ **ชื่อไฟล์ + บรรทัด/ฟังก์ชัน + สถานการณ์ที่ทำให้พัง (Failure Scenario)** ทุกข้อที่วิจารณ์
2. **Evidence-Based Critique:** ทุกข้อเสนอแนะต้องอ้างอิงจากปัญหาจริง (เช่น "Goroutine leak ใน `renderer.go` บรรทัด 84 เมื่อ Context ถูก Cancel ระหว่าง `WaitLoad`") ห้ามวิจารณ์ลอยๆ ว่า "โค้ดควรอ่านง่ายกว่านี้"
3. **Conflict Resolution โดย Judge:** หาก Critic-1 (เน้นความเร็ว/Performance) กับ Critic-2 (เน้นกันโดนแบน/Anti-Bot) เสนอขัดแย้งกัน Judge ต้องชั่งน้ำหนักตามเป้าหมายธุรกิจ (Domain Hunting ความแม่นยำสำคัญกว่าความเร็วสุดขีด) และฟันธงแนวทางเดียวที่ชัดเจน
4. **Exit Criteria (เกณฑ์ผ่าน Arena):**
   * `P0 Blockers == 0`
   * `go test ./...` + `go vet ./...` ผ่าน 100% (โปรไฟล์ CGO-free); `go test -race ./...` ผ่าน 100% **เฉพาะบนเครื่องที่ยืนยันแล้วว่ามี C toolchain** — ถ้ายังไม่มีให้บันทึกว่า gate ยังไม่ผ่าน ห้ามอ้างว่าผ่าน
   * `cd frontend && npm run build` ผ่าน 0 errors
   * `wails build` สร้างไฟล์ `.exe` สำเร็จ

---

## 5. แนวทางประยุกต์ใช้กับเครื่องมือจริง
* **Claude Code (Sub-agents / Task Tool):** วางไฟล์ `prompts/00-orchestrator-master-prompt.md` เป็นคำสั่งตั้งต้น แล้วให้ Claude Code เรียก Sub-agents ตาม Wave 1 -> 2 -> 3 จากนั้นสั่งรัน Arena Critics 4 ตัวพร้อมกันใน 1 Turn เพื่อประหยัดเวลา
* **Cursor / Antigravity / Cline / Crush CLI:** เปิดทีละ Session/Tab ตามบทบาทของ Agent-1 ถึง Agent-6 โดยแนบไฟล์ `docs/03-contracts-and-database-schema.md` + ไฟล์สเปกที่เกี่ยวข้องให้ทุกตัว จากนั้นเปิด New Chat ใหม่สำหรับ Arena Review เพื่อให้ Critic ไม่มีอคติ (Fresh Context) จากรอบที่เขียนโค้ดครับ
