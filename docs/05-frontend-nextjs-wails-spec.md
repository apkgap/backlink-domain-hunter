# 05 — Frontend Next.js + Wails v2 Detailed Specification

## 1. การตั้งค่า Next.js Static Export และ Wails v2

### `frontend/next.config.mjs`
```javascript
/** @type {import('next').NextConfig} */
const nextConfig = {
  output: "export",
  distDir: "out",
  images: {
    unoptimized: true,
  },
  trailingSlash: true,
};

export default nextConfig;
```

> `main.go` ต้องฝัง asset ด้วย `//go:embed all:frontend/out` ให้ตรง `distDir: "out"` (template Wails ใช้ `frontend/dist` ซึ่งจะทำให้ build ล้มหรือฝัง asset เก่า)

### `wails.json` (ตั้งค่าให้ `wails dev` และ `wails build` ทำงานลื่นบน Windows)
```json
{
  "$schema": "https://wails.io/schemas/config.v2.json",
  "name": "backlink-domain-hunter",
  "outputfilename": "BacklinkDomainHunter",
  "frontend:dir": "frontend",
  "frontend:install": "npm install",
  "frontend:build": "npm run build",
  "frontend:dev:watcher": "npm run dev",
  "frontend:dev:serverUrl": "http://localhost:3000",
  "wailsjsdir": "./frontend/src/lib",
  "author": {
    "name": "Developer"
  }
}
```

---

## 1.1 แหล่ง component: shadcn.io/ui + Tailwind (ข้อเท็จจริงที่ห้ามเข้าใจผิด)

**คำขอ:** ใช้ `https://www.shadcn.io/ui` เป็นแหล่ง component ของ frontend

**ข้อเท็จจริงที่ตรวจแล้ว:**
* `shadcn.io` เป็นโปรเจกต์อิสระที่สร้างบน `shadcn/ui` (หน้า quickstart ของเขาเขียนว่า "shadcn.io is an independent project built on shadcn/ui") ไม่ใช่ตัว official `ui.shadcn.com`
* component ของ shadcn **เป็น Tailwind-based** (ติดตั้งเป็น source code ที่ใช้ Tailwind classes + CSS variables) ดังนั้น **"ใช้ shadcn แทน Tailwind" ทำไม่ได้** — Tailwind v4 ยังเป็น styling engine เหมือนเดิม ที่เปลี่ยนคือ *แหล่งที่มาของ component* ไม่ใช่ *ตัวจัดสไตล์*
* การเข้าถึง shadcn.io มีเงื่อนไข: หน้า MCP quickstart ระบุว่า MCP URL มาพร้อม Pro และฝัง personal token ("treat it like an API key"), หน้า component เขียนว่า "Free with an account" — **ห้ามเดา/ฝัง token และห้าม sign-in**

**ผลตรวจจริง (11 ธ.ค. 2026): shadcn.io เป็น auth-gated — ใช้ไม่ได้โดยไม่ต้อง login**
* `GET https://www.shadcn.io/r/button.json` → **401**
* `npx shadcn@latest view @shadcn-io/button` (config `{"registries":{"@shadcn-io":"https://shadcn.io/r/{name}.json"}}`) → `Error: You are not authorized to access the item ... [Unauthorized] Sign in (free) for your install command. Your token is at https://www.shadcn.io/dashboard/account: add it to the URL as ?token=…, or set SHADCNIO_TOKEN`
* หน้า component แสดง "Sign in to get your install command — Free with an account. It carries your token…"
* **ข้อสรุป:** ไม่มี public URL template ที่ใช้ได้ → ไม่ได้ config `@shadcn-io` ใน `components.json`, ไม่ sign-in, ไม่ฝัง token; ติดตั้ง primitives จาก registry official `@shadcn` แทน (`init --base radix --preset nova`, 29 ไฟล์ใน `components/ui/`)
* ถ้าผู้ใช้มีบัญชี shadcn.io และต้องการ item จากที่นั่นจริง: ให้ผู้ใช้ใส่ token เองผ่าน env (`SHADCNIO_TOKEN`) แล้วค่อย config namespace — ห้าม agent หา/ฝัง token เอง

**ข้อตัดสิน:**
1. ติดตั้ง component ด้วย shadcn CLI (`npx shadcn@latest`) ตาม skill ที่ติดตั้งใน repo (`.agents/skills/shadcn/`) — ห้ามเขียน component primitives เอง
2. พยายามใช้ item จาก `shadcn.io` ก่อน (config namespace `@shadcn-io` ใน `components.json` ตามรูปแบบ `{ "registries": { "@shadcn-io": "<url template ที่มี {name}>" } }`) **เฉพาะเมื่อพิสูจน์แล้วว่าติดตั้งได้โดยไม่ต้อง login**
3. ถ้า shadcn.io ต้องใช้บัญชี/token → ใช้ registry official `@shadcn` (built-in) แทนสำหรับ primitives ที่จำเป็น แล้ว **รายงานสิ่งที่บล็อก** พร้อม output คำสั่งที่พิสูจน์ ห้ามเงียบๆ เปลี่ยนแหล่ง
4. Tailwind v4 + `@theme inline` ใน `globals.css` ไฟล์เดียว (ห้ามสร้างไฟล์ CSS ที่สอง) ตาม skill

---

## 2. โครงสร้างโฟลเดอร์ Frontend (`frontend/src/`)

```text
frontend/src/
├── app/
│   ├── layout.tsx               # Root layout (Dark theme เดียวใน MVP, Toaster, Font)
│   ├── globals.css              # Tailwind CSS + shadcn/ui variables
│   └── page.tsx                 # Main Desktop App Shell (Sidebar Jobs + Active Workspace)
├── components/
│   ├── ui/                      # ติดตั้งด้วย shadcn CLI (ห้ามเขียนมือ) — แหล่ง item ดู §1.1
│   ├── layout/
│   │   ├── SidebarJobs.tsx      # รายชื่อประวัติ Job, ปุ่มสร้างงานใหม่, ลบงาน, สถานะ Browser Health
│   │   └── TopActionBar.tsx     # ปุ่ม Pause/Resume/Stop, Export Excel, Export JSON, Export CSV
│   ├── scan/
│   │   ├── NewScanModal.tsx     # ฟอร์มใส่ Batch URLs (<textarea>) + ตั้งค่า Mode/MaxPages/Delay/Filter
│   │   ├── ProgressBanner.tsx   # แถบ Progress เรียลไทม์, URL ปัจจุบัน, Live Log Drawer
│   │   └── StatsOverview.tsx    # 4 การ์ดสรุป: Total Outbound, Broken 404, Dead Domains, Available Domains
│   └── table/
│       ├── LinksFilterBar.tsx   # ช่องค้นหา, ตัวกรอง Status/Availability/Placement/Dofollow, ปุ่ม Recheck Selected
│       ├── LinksDataTable.tsx   # ตารางผลลัพธ์แบบ Pagination, Checkbox เลือก Recheck, Quick-Action Links
│       └── StatusBadges.tsx     # Badge + status CSS variables (§4.2) แยกสีชัดเจน: Available เขียว, 404 ส้ม, Blocked WAF ม่วง, Boilerplate เทา
├── lib/
│   ├── wailsjs/                 # Auto-generated โดย Wails CLI (ห้ามแก้ด้วยมือ)
│   ├── wails-bridge.ts          # Safe Client-Only Wrapper (มี Fallback Mock ตอนรัน `npm run dev` นอก Wails)
│   ├── mock-backend.ts          # mock backend สำหรับ fallback (แยกไฟล์เดียว ห้ามปนใน bridge)
│   └── types.ts                 # TypeScript Interfaces ที่ตรงกับ `internal/models/types.go` 100%
├── store/
│   └── useScanStore.ts          # Zustand Store จัดการ Active Job, Progress, Filters, Table Data, Selected Rows
└── hooks/
    └── use-scan-events.ts       # subscribe 4 events ผ่าน bridge แล้วป้อนเข้า store (ที่เดียว)
```

---

## 3. กฎสำคัญของ UI / State Management (ป้องกันค้างและบั๊ก)

### 3.1 Safe Wails Bridge (`lib/wails-bridge.ts`)
* ทุกไฟล์ที่เรียก `wailsjs` ต้องประกาศ `'use client'`
* สร้าง Wrapper ตรวจสอบ `typeof window !== "undefined" && Boolean((window as any).go)` เพื่อป้องกัน `next build` พังตอน Prerender และสามารถเปิดดู UI ในเบราว์เซอร์ปกติระหว่างพัฒนาได้
* **Gotcha `EventsOff`:** Wails v2 `EventsOff(eventName)` ลบ handler **ทั้งหมด** ของ event นั้น ไม่ใช่แค่ตัวที่ subscribe ไว้ → ออกแบบให้มี subscriber เดียวต่อ event (ตอนนี้ subscribe ที่ `hooks/use-scan-events.ts` ที่เดียว) ถ้าจะเพิ่ม subscriber ที่สองต้องแก้กลไก unsubscribe ก่อน
* mock backend ต้อง `detach()` เมื่อ handler ตัวสุดท้าย unsubscribe เพื่อไม่ให้ interval ค้างใน browser mode

### 3.2 Server-Side Pagination แทนการเก็บ Array มหาศาลใน RAM
* เมื่อสแกนเว็บใหญ่ 500 หน้า อาจได้ Outbound Links มากถึง `20,000+` รายการ
* **ห้าม** ยัดลิงก์ทั้งหมดเข้า Zustand State แล้วให้ React เรนเดอร์พร้อมกัน
* ให้หน้าตารางเรียก `QueryLinks(filter)` ดึงทีละ `50` (default) หรือ `100` แถวจาก SQLite ผ่าน selector {50,100} โดยเมื่อได้รับ Event `scan:progress` จะอัปเดตเฉพาะตัวเลขในการ์ด Stats และรีเฟรชตารางหน้าปัจจุบันแบบ throttle/maxWait (อย่างช้าทุก 1.5 วินาทีระหว่างที่กำลังสแกน — debounce แบบ reset ทุก event จะอดตายเพราะ event มา 4 ครั้ง/วินาที)
* **Full pagination (คำขอผู้ใช้):** แถบแบ่งหน้าต้องมี first / prev / ปุ่มเลขหน้าพร้อม ellipsis (เช่น `1 … 4 5 6 … 20`) / next / last และช่อง jump-to-page; คง selector {50,100} และ label `Showing X–Y of Z`; จำนวนหน้า = `ceil(TotalCount / pageSize)`; ยังเป็น server-side pagination (`LIMIT ? OFFSET ?`) ห้ามโหลดทุกแถว

### 3.3 Quick-Action Links สำหรับสาย Domain Hunter
**ทุกแถว**มีปุ่มไอคอนขนาดเล็กเปิดเบราว์เซอร์ภายนอก (`BrowserOpenURL` ของ Wails) — เป็นเครื่องมือค้นคว้าใช้ได้กับทุกโดเมน ไม่จำกัดเฉพาะ `AVAILABLE`/`DEAD_DOMAIN` (คำขอผู้ใช้; การ gate แบบเดิมทำให้คอลัมน์ Actions ว่างเป็นส่วนใหญ่หลัง mock ถูกแก้ให้ตรง semantics จริง) โดยคงการเน้นแถว `AVAILABLE`/`DEAD_DOMAIN` ด้วย badge:
1. **Wayback History:** `https://web.archive.org/web/*/{targetRootDomain}`
2. **Ahrefs Free Checker:** `https://ahrefs.com/backlink-checker` (พร้อมปุ่ม Copy ชื่อโดเมนลง Clipboard อัตโนมัติ)
3. **Whois / Registrar Check:** `https://www.namecheap.com/domains/registration/results/?domain={targetRootDomain}` (หรือ `https://www.thnic.co.th/whois/` สำหรับ `.th`)

### 3.4 UX รายละเอียดที่ช่วยให้ใช้งานจริงง่ายขึ้น
* **Browser Health Indicator:** มุมล่างซ้ายของ Sidebar แสดงสถานะว่าตรวจพบ `Chrome/Edge` บนเครื่องแล้ว (ไฟเขียว) เพื่อให้มั่นใจว่าโหมด `JS_RENDER` พร้อมใช้งานทันที
* **Preset Filter Tabs ด้านบนตาราง:**
  * `All Links`
  * `Available Domains` (แสดงตัวเลข Badge สีเขียว)
  * `Broken 404 (In-Content)` (กรอง `BROKEN_404` + `CONTENT` ให้อัตโนมัติ)
  * `Needs Manual Check` (รวม `MANUAL_CHECK` และ `BLOCKED_WAF` เผื่อผู้ใช้กด Recheck) — ส่ง `LinkFilter.Preset="NEEDS_ATTENTION"` ครั้งเดียว ห้ามเรียก `QueryLinks` สองครั้งแล้ว merge เอง เพราะ pagination/`TotalCount` จะพัง
* **Export CSV (amendment K):** ปุ่ม Export CSV ข้าง Export Excel/JSON ส่งออกทุกแถวของ job เป็น `.csv` ผ่าน `ExportCSV` (`docs/03` §2) — UTF-8 มี BOM เปิดใน Excel แล้วไทยไม่เพี้ยน, CRLF, RFC4180; toast `Saved: <path>` / `Export cancelled` / `Export failed` เหมือน export อื่น
* **Live Log Console (Collapsible):** แถบ Log พับเก็บได้ด้านล่าง แสดงการทำงานสด เช่น `Found sitemap.xml (420 URLs)`, `Switched to JS_RENDER for nextjs-site.com`, `RDAP Rate limit hit, backing off...`

---

## 4. กฎสไตล์ที่ผูกมัด (จาก skill `shadcn` ที่ติดตั้งใน repo)

skill อยู่ที่ `.agents/skills/shadcn/` — อ่าน `SKILL.md` + `rules/styling.md`, `rules/forms.md`, `rules/composition.md`, `rules/icons.md`, `customization.md` ก่อนเขียน UI ทุกครั้ง
กฎข้างล่างบังคับใช้กับโปรเจกต์นี้ และทับข้อความเก่าในเอกสารนี้ถ้าขัดกัน

### 4.1 กฎทั่วไป
* `className` ใช้จัด layout เท่านั้น (`max-w-md`, `mx-auto`, `mt-4`) ห้าม override สี/typography ของ component; ลำดับการปรับหน้าตา: built-in variant → semantic token → CSS variable
* ห้าม raw palette (`bg-blue-500`, `text-emerald-600`) ใช้ `bg-primary`, `text-muted-foreground`, `text-destructive`
* ห้าม `dark:` override เอง semantic tokens จัดการ light/dark ผ่าน CSS variables (MVP ใช้ dark theme เดียว ไม่มี toggle)
* ห้าม `space-x-*`/`space-y-*` ใช้ `flex gap-*` หรือ `flex flex-col gap-*`
* width = height ใช้ `size-*`; ข้อความยาวใช้ `truncate`
* conditional classes ใช้ `cn()` ห้ามเขียน ternary ใน className string
* ห้ามใส่ z-index เองบน overlay (Dialog, Sheet, Drawer, Popover, Tooltip, DropdownMenu จัดการ stacking เอง)
* ฟอร์มใช้ `FieldGroup` + `Field` (+ `FieldLabel`, `FieldDescription`) ห้าม `div` + `space-y-*`; validation ใช้ `data-invalid` บน Field และ `aria-invalid` บน control; option set 2–7 ตัวเลือกใช้ `ToggleGroup`
* `TabsTrigger` ต้องอยู่ใน `TabsList`; Dialog/Sheet/Drawer ต้องมี Title (ใช้ `className="sr-only"` ถ้าซ่อนทางสายตา)
* Icon ใน Button ใช้ `data-icon="inline-start"` หรือ `"inline-end"` ห้ามใส่ size class บน icon ใน component
* ใช้ component แทน markup เอง: `Badge` (สถานะ), `Alert` (callout), `Empty` (ไม่มีข้อมูล), `Skeleton` (loading), `Separator` (เส้นคั่น), `Progress` (แถบ progress), `Spinner` + `disabled` (ปุ่มกำลังทำงาน เพราะ Button ไม่มี `isPending`/`isLoading`)
* Card ใช้ composition เต็ม (`CardHeader`/`CardTitle`/`CardDescription`/`CardContent`/`CardFooter`) ไม่ยัดทุกอย่างลง `CardContent`
* Item อยู่ใน Group เสมอ (`SelectItem` → `SelectGroup`, `DropdownMenuItem` → `DropdownMenuGroup`, `CommandItem` → `CommandGroup`)
* loading text ใช้ `shimmer` utility ห้ามเขียน `@keyframes` เอง; scroll edge fade ใช้ `scroll-fade`
* ใช้ `asChild` (radix) หรือ `render` (base/ui-sdk) ตามค่า `base` จริงจาก `npx shadcn@latest info` ห้ามเดา

### 4.2 Status tokens (แทนสีดิบใน `StatusBadges`)
ประกาศ CSS variables ใน `globals.css` ไฟล์เดียว (`:root`/`.dark` + `@theme inline`) แล้วใช้ผ่าน utility ที่ลงทะเบียนไว้ ห้ามสร้างไฟล์ CSS ที่สอง

| token | ใช้กับสถานะ | ความหมายเชิงสายตา |
| :-- | :-- | :-- |
| `--status-available` | `AVAILABLE` | เขียว: โดเมนว่าง น่าซื้อ |
| `--status-broken` | `BROKEN_404` | ส้ม: หน้าหายแต่โดเมนยังอยู่ |
| `--status-blocked` | `BLOCKED_WAF`, `SERVER_5XX`, `TIMEOUT` | ม่วง: ยังสรุปไม่ได้ ห้ามตีความเป็นเสีย |
| `--status-manual` | `MANUAL_CHECK` | ต้องเช็กด้วยมือ |
| `--status-active` | `ACTIVE_200`, `REDIRECT` | ปกติ |
| `--status-boilerplate` | placement `BOILERPLATE`, `UNKNOWN` | เทา: ลิงก์นอกเนื้อหา |
| `--status-parked` | flag `parked` | หน้า raoขายโดเมน (อย่าเชื่อ 200) |
| `--status-soft404` | flag `soft404` | ตอบ 200 แต่เนื้อหา not found |
| `--status-hijack` | flag `hijack` | chain จบที่ home/parking ของ root อื่น |

กฎ: `Badge` เป็นตัวแสดงสีของสถานะ; ห้าม raw palette; ถ้าต้องเพิ่มสีใหม่ให้เพิ่ม variable ในไฟล์เดิมและลงทะเบียนใน `@theme inline`

### 4.3 เกณฑ์ตรวจรับฝั่งสไตล์ (เพิ่มจาก M7/M8 ใน `00-build-plan.md`)
* `npm run build` exit 0 และมี `frontend/out/index.html`
* grep ใน `frontend/src` แล้วไม่พบ: `space-y-`/`space-x-`, `dark:bg-`/`dark:text-`, raw palette (`bg-(red|blue|green|emerald|orange|purple|gray)-[0-9]`), `z-50`/`z-[` บน overlay
* `types.ts` mirror ตรงกับ `docs/03` §1 (รวม `LogPayload`, `RecheckUpdatedPayload`, `LinkFilter.preset`)
* preset tab "Needs Manual Check" ส่ง `preset: "NEEDS_ATTENTION"` ใน `QueryLinks` ครั้งเดียว ไม่เรียกสองครั้งแล้ว merge
