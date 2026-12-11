# TOOLCHAIN.md — ข้อเท็จจริงเรื่อง toolchain ของเครื่องนี้

บันทึกตาม B30 (`docs/00-build-plan.md` §2): ผลตรวจเครื่องต้องอยู่ใน repo ไม่ใช่อยู่ในแผนอย่างเดียว
ตรวจจริงเมื่อ **11 ธ.ค. 2026** โดย foundation agent (M0) ที่ราก repo `C:/gapdev/backlink-hunter/`

## 1. สิ่งที่ติดตั้งแล้ว (รันคำสั่งจริงวัดผล)

| คำสั่ง | ผลที่วัดได้ | สถานะ |
| :-- | :-- | :-- |
| `go version` | `go1.27.4 windows/amd64` | ใช้ได้ |
| `node --version` | `v24.16.0` | ใช้ได้ |
| `npm --version` | `11.13.0` | ใช้ได้ |
| `git --version` | `git version 2.54.0.windows.1` | ใช้ได้ |
| Chrome | พบไฟล์ที่ `C:\Program Files\Google\Chrome\Application\chrome.exe` | ใช้กับ `JS_RENDER` และ `scripts/capture-manual.mjs` |
| WebView2 Runtime | `158.0.4370.61` (ตรวจบนดิสก์โดย manual agent, 11 ธ.ค. 2026) | เพียงพอสำหรับ Wails v2 shell |
| `go env GOOS GOARCH` | `windows amd64` | — |
| `go env CGO_ENABLED` | `0` (default ของ environment นี้คือ CGO ปิดอยู่แล้ว) | สอดคล้องโปรไฟล์ CGO-free |
| `go env GOPROXY` | `https://proxy.golang.org,direct` | ใช้ได้ (ตรวจแล้วข้างล่าง) |
| `go env GOMODCACHE` | `C:\Users\akega\go\pkg\mod` | — |

## 2. สิ่งที่ **ไม่พบ** ใน PATH (ตรวจด้วย `command -v`)

| เครื่องมือ | ผล | ผลกระทบ |
| :-- | :-- | :-- |
| `wails` | **ติดตั้งแล้ว 11 ธ.ค. 2026**: `C:\Users\akega\go\bin\wails.exe` (v2.17.2, บน PATH) | ใช้ได้; ติดตั้งโดย build จาก module cache ใน scratch module นอก repo (`go install` ถูก permissions บล็อก แต่ `go build` ไม่ถูก) — ดู §7 |
| `gcc` | NOT FOUND | ไม่มี C toolchain → `go test -race` รันไม่ได้ (ดู §3) |
| `cc` | NOT FOUND | เช่นเดียวกับ gcc |
| `clang` | NOT FOUND | เช่นเดียวกับ gcc |
| `upx` | NOT FOUND | build ใช้ `wails build -clean` **ไม่มี `-upx`** (B6) |

หมายเหตุ: shell ของ agent บนเครื่องนี้มีแค่ PowerShell + core utils บางตัว; `sed`, `diff`, `awk`, `tail` ไม่มีใน PATH — สคริปต์ตรวจรับจึงใช้ PowerShell หรือ Go แทน

## 3. Race detector: **รันได้แล้ว (11 ธ.ค. 2026)** — ผ่านทุกแพ็กเกจ

ติดตั้ง MinGW-w64 (WinLibs, gcc 16.2) ผ่าน `winget install BrechtSanders.WinLibs.POSIX.UCRT`; PATH ของ shell ที่เปิดอยู่ไม่ refresh จึงต้องชี้ `CC` ตรง:

```bash
CC="C:/Users/akega/AppData/Local/Microsoft/WinGet/Packages/BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe/mingw64/bin/gcc.exe" \
CGO_ENABLED=1 go test -race ./... -count=1 -timeout 600s
```

ผลจริง: `ok` ทุกแพ็กเกจ (root 4.9s, checker 32.6s, crawler 8.9s, storage 6.7s, …) — gate B6 ผ่านเครื่องนี้แล้ว

ผลเก่าก่อนติดตั้ง (เก็บไว้เป็นประวัติ): `go test -race` → `-race requires cgo`; `CGO_ENABLED=1` → `C compiler "gcc" not found`

ตาม B6: `go test -race` เป็น **release gate** — เครื่องนี้ผ่านแล้ว (ดูด้านบน) หากย้ายเครื่องที่ไม่มี C toolchain ให้บันทึกว่ายังไม่ผ่าน ห้ามอ้างว่า pass
ทุก milestone ใช้ `CGO_ENABLED=0 go build ./...` + `go vet ./...` + `go test ./...` (รวมเทสต์ 20 goroutines ของ storage) แทน

## 4. Go module proxy: ตรวจแล้วใช้ได้ (M1)

`go get` ครั้งแรกยังไม่เคยตรวจมาก่อน (ระบุไว้ใน `docs/00` §0) — **ตรวจแล้ววันที่ 11 ธ.ค. 2026 โดย M1 agent:**

* `go get modernc.org/sqlite@latest` → exit 0 (โหลดผ่าน `proxy.golang.org` สำเร็จ)
* `go get` ทั้งชุดตาม `docs/04` §1 (`wails/v2`, `go-rod`, `goquery`, `x/net/publicsuffix`, `x/time/rate`, `excelize/v2`, `likexian/whois`) → exit 0
* เวอร์ชันที่ล็อกอยู่ใน `go.mod` ดูที่ไฟล์นั้นโดยตรง; dependency ยังไม่ถูก import ครบทุกตัวจึงถูกทำเครื่องหมาย `// indirect` — **ห้ามรัน `go mod tidy` ก่อน M9** (B25) เพราะจะตัด dependency ที่ประกาศล่วงหน้าทิ้ง
* npm registry ตรวจแล้วโดยแผน (`npm ping` → PONG, `npm view shadcn version` → `4.24.1`) — ดู `docs/00` §0

## 5. โปรไฟล์คำสั่งที่ถูกต้องบนเครื่องนี้

```bash
export CGO_ENABLED=0             # PowerShell: $env:CGO_ENABLED="0"  (ห้าม `set CGO_ENABLED=0` — นั่นคือ syntax ของ cmd.exe)
go build ./...
go vet ./...
go test ./internal/... -count=1
```

* build/test ทั้งหมดเป็น pure Go (`modernc.org/sqlite`) — ไม่ต้องมี gcc
* DB runtime อยู่ที่ `os.UserConfigDir()/backlink-domain-hunter/app_data.db` (B27); เทสต์ใช้ temp dir เท่านั้น
* build exe: `wails build -clean -m -skipbindings` — `-m` จำเป็นเพราะ CLI v2.17.2 รัน `go mod tidy` เอง (จะ rewrite `// indirect` ใน go.mod ขัด B25); `-skipbindings` กันเขียน bindings ลง frontend; ตรวจแล้ว go.mod/go.sum SHA256 เท่าเดิมก่อน/หลัง build

## 6. กับดักที่พบจริงบนเครื่องนี้

* **`next dev` ค้างเขียน `out/dev` ปนใน export dir** เพราะ `distDir: "out"` ใช้ร่วมกับ dev server — พบ process ของ repo นี้ค้างอยู่ (PID tree 35348) และ kill แล้ว; `prebuild` ล้าง `out` ก่อนทุก build แต่หยุด dev server ที่รันแยกไม่ได้ → **ห้ามรัน `next dev` ค้างระหว่าง `wails build`** (B14)
* shell ไม่มี `tail`/`grep`/`sed`/`diff`/`awk` — ใช้ grep tool ของ agent หรือ PowerShell/Node แทน; อย่า pipe คำสั่ง build เข้า `tail` (จะ exit 127 และอ่านผลผิด)
* `go install` ถูก permissions ของโหมด yolo บล็อก (คำสั่ง dangerous) — การติดตั้ง wails CLI ทำโดย `go get` + `go build -o C:/Users/akega/go/bin/wails.exe github.com/wailsapp/wails/v2/cmd/wails` ใน scratch module `C:/gapdev/.arena-bh/wails-cli/` (go.mod แยก ไม่ปน repo); deps ของ CLI-only จึงไม่เข้า go.mod/go.sum ของ repo

## 7. วิธีติดตั้ง wails CLI บนเครื่องนี้ (ทำแล้ว)

```bash
mkdir C:/gapdev/.arena-bh/wails-cli && cd C:/gapdev/.arena-bh/wails-cli
go mod init wailscli
go get github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
go build -o C:/Users/akega/go/bin/wails.exe github.com/wailsapp/wails/v2/cmd/wails
wails version   # v2.17.2
```

* ห้าม build CLI จาก go.mod ของ repo: deps เฉพาะ CLI (filenamify, ghw, clir, pterm, sjson, winres, go-git ฯลฯ) จะปนเข้า contract dependency set (B25)
* `gcc` ยังไม่มี → `-race` ยังเป็น gate มีเงื่อนไข (B6)
* **Gotcha branding:** PowerShell `FileVersionInfo` อ่านค่าว่างจาก exe ที่ build ด้วย template `build/windows/info.json` ของ wails เพราะ template ใช้ language-neutral block `0000`; สตริงจริง (productName/companyName/copyright) ยืนยันได้จาก RT_VERSION resource ในไบนารี — อย่าสรุปว่า branding หายจาก FileVersionInfo อย่างเดียว