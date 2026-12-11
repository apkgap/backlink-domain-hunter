# Universal Outbound Backlink & Expired Domain Hunter — Master Engineering Blueprint

ชุดเอกสารออกแบบและวางแผนการพัฒนาโปรแกรม Desktop (`.exe`) สำหรับสแกน **Outbound Backlinks ทั้งเว็บไซต์** (รองรับทั้งเว็บ Static/SSR และเว็บ JavaScript อย่าง Next.js/React), แยกแยะ **Broken Links (404)** ออกจาก **โดเมนหมดอายุ (`DEAD_DOMAIN` / `AVAILABLE`)**, เช็ก **RDAP/Whois + Wayback Machine**, และ Export รายงานเป็น **Excel (`.xlsx`) / JSON**

**Tech Stack หลัก:**
* **Desktop Wrapper:** Wails v2 (แพ็กเป็น `.exe` บน Windows โดยไม่ต้องพึ่ง CGO)
* **Backend:** Go (`go-rod`, `goquery`, `golang.org/x/net/publicsuffix`, `modernc.org/sqlite`, `excelize/v2`, `log/slog`)
* **Frontend:** Next.js (App Router + `output: 'export'`), TypeScript (`.tsx`), Tailwind CSS, shadcn/ui, Zustand

---

## สารบัญเอกสารในชุดนี้ (File Index)

| ลำดับ | ไฟล์ | เนื้อหาหลัก |
| :---: | :--- | :--- |
| 0 | `README.md` | ภาพรวมชุดเอกสารและลำดับการอ่าน/สั่งงาน AI |
| 00 | `00-build-plan.md` | **แผนใช้งานจริง**: ข้อตัดสินที่ผูกมัด, milestone M0–M9 ที่ทุกขั้นมี gate รันได้จริง, cut list, งาน 5 อย่างแรก, amendment record |
| 1 | `01-product-and-business-spec.md` | มุมมองธุรกิจ, User Journey, ขอบเขตฟีเจอร์ (MVP vs Phase 2) และ Non-Goals |
| 2 | `02-system-architecture-and-crosscheck.md` | สถาปัตยกรรมระบบ, Data Flow, และ **Cross-Check Audit 12 จุดเสี่ยงทางเทคนิค** |
| 3 | `03-contracts-and-database-schema.md` | **Frozen Contracts** (Go Structs, TS Types, Wails RPC/Events, SQLite WAL Schema) |
| 4 | `04-backend-go-spec.md` | สเปกละเอียดฝั่ง Go: Sitemap/Crawler, `go-rod` Renderer, eTLD+1, Status/RDAP/Whois, Wayback, Excel |
| 5 | `05-frontend-nextjs-wails-spec.md` | สเปกละเอียดฝั่ง Next.js Static Export + Wails Binding, Zustand Store และ Event Throttling |
| 6 | `06-development-roadmap-and-testing.md` | ขอบเขตงานรายโมดูล (M1–M7), Test Matrix, เกณฑ์ตรวจรับงาน และวิธี Build `.exe` (ลำดับใช้งานจริงอยู่ที่ `00-build-plan.md`) |
| 7 | `07-swarm-and-arena-playbook.md` | คู่มือปฏิบัติการ **Swarm (แบ่ง Sub-Agent สร้าง)** + **Arena (รุมตรวจ/โต้แย้งโครงสร้างโค้ด)** |
| 8 | `08-ideas-and-use-cases.md` | ต่อยอดทำเงิน: plays 8 แบบ + อัปเกรดแก้ความ "ทื่อ" เรียงตามความคุ้ม + ข้อควรระวัง |
| 9 | `09-research-competitive-features.md` | research คู่แข่ง + workflow จริง: pain → feature backlog เรียงตามความคุ้ม พร้อมแหล่งอ้างอิง |
| P0 | `prompts/00-orchestrator-master-prompt.md` | Master Prompt สำหรับสั่ง AI ตัวหลักควบคุม Swarm -> Arena Loop |
| P1 | `prompts/01-swarm-subagent-prompts.md` | ชุด Prompt พร้อมก๊อปปี้สำหรับ Sub-Agent ทั้ง 6 ตัว (Builder Agents) |
| P2 | `prompts/02-arena-review-prompts.md` | ชุด Prompt พร้อมก๊อปปี้สำหรับ Critic Agents ทั้ง 4 ตัว + 1 Chief Judge (Arena) |

---

## วิธีนำชุดเอกสารนี้ไปใช้งานจริงกับ AI Coding Agents

1. **เอกสารอยู่ที่ `docs/` ราก repo แล้ว** — อ้างอิง `docs/...` ใน `prompts/**` ใช้ได้ตรงตัว; อ่าน `00-build-plan.md` ก่อนเริ่มงานเสมอ (เป็นแผนใช้งานจริงที่แทนตาราง milestone ใน `06`)
2. **Freeze Contract ก่อนเริ่มเขียนโค้ด:** อ่านไฟล์ `02` (Cross-Check) และ `03` (Contracts) ให้เข้าใจตรงกันก่อน เพื่อให้ Sub-Agent ทุกตัวใช้ชื่อ Struct, SQL Table และ Event Name ชุดเดียวกัน 100%
3. **รัน Swarm Phase (แบ่ง Sub-Agent สร้างงานขนานกัน):** ใช้ Prompt จาก `prompts/00-orchestrator-master-prompt.md` และ `prompts/01-swarm-subagent-prompts.md` แบ่งงานให้ Sub-Agent 6 ตัวรับผิดชอบคนละโมดูลโดยไม่ทับไฟล์กัน
4. **รัน Arena Phase (รุมวิจารณ์และแก้จุดอ่อน):** หลังจบรอบ Build หรือจบแต่ละ Milestone ให้รัน Critic Agents 4 ตัว + Judge จาก `prompts/02-arena-review-prompts.md` เพื่อไล่บี้หาบั๊กเรื่อง Concurrency, Memory Leak, `.th` Whois False Positive และ Wails Static Export ก่อน Merge โค้ดจริง

> **คู่มือการใช้งานภาษาไทยพร้อม screenshot:** [`manual/README.md`](manual/README.md) (5 บท + ภาพจาก headless Chrome, สร้างใหม่ได้ด้วย `node scripts/capture-manual.mjs`)
