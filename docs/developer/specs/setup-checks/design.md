# 開工前的檢查：說對、說中文、做得到 — 設計

為什麼做這件事：見 [`README.md`](README.md)。

## 原則

- **Go 給代號與事實，頁面說話。** 這和 engine 的步驟（`stepWords`）、AI 呼叫的可以改善的地方（`findingWords`）同一套做法。終端機的 `awkit doctor` 照舊印英文的 `Message`，不受影響。
- **工具自己說的錯不翻。** docker、git、設定檔的驗證、provider 的回覆說了什麼，頁面標「原文」照原樣顯示。翻一段任意的錯誤訊息只會猜錯。
- **頁面做得到的處理，就在頁面上做。** 只有終端機做得到的（安裝工具、`gh auth login`、`awkit upgrade`），寫出要打的那一行，並說明為什麼只能在終端機做。

## 檢查帶代號與事實（Go）

新的套件 `internal/healthcheck`：

```go
// Check 是一項檢查：代號固定（頁面用它），Name 是終端機印的名字。
type Check struct{ ID, Name string }

// Kind 是一項檢查可能查到的一種結果，F 是說它要用的事實。
type Kind[F any] struct{ ... }

// Find 宣告一種結果；同一項檢查的同一個代號宣告兩次會 panic（在 init，任何測試都會抓到）。
func Find[F any](c Check, found string) Kind[F]

// With 是這一次查到的：哪一項、哪一種、事實。
func (k Kind[F]) With(facts F) Said

type Said struct {
	ID, Name, Found string
	Facts any // F，以 JSON 給頁面
}

// Catalog 是宣告過的每一種結果，和它的事實名稱（F 的 json 欄位名）。
func Catalog() []Entry
```

- `kickoff.CheckResult` 與 `doctor.CheckResult` 都內嵌 `healthcheck.Said`。結果只經 `Kind.With` 做出來，所以每一個結果都帶代號；事實的種類在編譯時就對得上（`F` 是 struct）。
- 事實可以是清單（例如每一家 provider 用的人和回覆），以 JSON 陣列給頁面。
- 「這項不適用」（沒有用到 agy、不是容器模式）照舊回空的結果，`doctor.Setup` 看到空的 `ID` 就不列。
- 工作台的 `CheckView` 多 `id`、`found`、`facts`。

### 每一項的代號

工作需要的（`doctor.Setup`，問的是 `kickoff`）：

| 檢查 | 代號 | 結果 |
|---|---|---|
| gh | `gh-cli` | `missing`、`installed` |
| gh 的登入 | `gh-auth` | `signed-out`、`signed-in` |
| Claude Code | `claude-cli` | `missing`、`installed` |
| 寫程式的那一家的 CLI | `implementer-cli` | `missing`、`installed`（事實：`backend`、`program`） |
| 設定檔 | `config` | `unreadable`、`invalid`（`error`）、`valid`（`project`、`unread`、`renamed`） |
| repo 的路徑 | `repo-paths` | `unchecked`、`missing`（`error`）、`exist` |
| 執行環境 | `agent-image` | `config-unreadable`、`unplanned`、`no-docker`（`error`、`image`）、`not-built`（`image`）、`built-untried`、`built`（`image`、`tools`） |
| 跑容器的 runc | `container-runtime` | `runc-unsaid`、`runc-unreadable`、`runc-fixed`、`runc-behind`（`runc`、`engine`、`escapes`、`reviewed`） |
| 借用的登入 | `agent-logins` | `config-unreadable`、`missing`、`borrowed`（`logins`：每一家的種類、方案、來源、問題） |
| 防注入的分類器 | `classifier` | `config-unreadable`、`removed`、`unknown`、`off`、`agents-unreadable`、`judge-unreadable`、`judge` |
| 其他廠商的模型 | `providers` | `config-unreadable`、`invalid`、`answer`、`unused`、`failing`（`providers`：名稱、金鑰變數、誰用、回覆） |
| agy | `agy-cli` | `missing`、`outdated`、`installed`（`users`：角色代號） |
| git 的 remote | `git-remote` | `not-a-repository`、`no-origin`、`origin`（`url`） |
| 整合分支 | `integration-branch` | `unchecked`、`unset`、`on-origin`、`not-pushed`、`missing`、`unasked-here`、`unasked-missing`（`branch`） |
| GitHub 的 repository | `github-repo` | `no-gh`、`unknown`、`repo`（`repo`） |
| 寫入權限 | `write-access` | `no-gh`、`unknown-repo`、`unasked`、`can-write`、`read-only`（`login`、`repo`） |
| 沒 commit 的變更 | `git-status` | `unreadable`（`error`）、`changes`（`files`）、`clean` |

之前的工作留下的（`doctor.RunAll`）：`layout`（`old`）、`loop-count`（`left`）、`attempts`（`left`）、`stop-marker`（`none`、`left`）、`lock`（`none`、`stale`、`present`）、`github-label`（`needs-human-review`、`review-failed`、`worker-failed`、`in-progress`，事實：`count`、`issues`）、`deprecated-file`、`temp-tickets`、`session-files`、`orphan-tmp`、`config-version`（`old`）、`jittest-calibration`（`suggest-block`）。

`awkit run` 自己的停止標記與鎖的檢查（`kickoff.CheckStopMarker`、`CheckLockFile`）只在終端機印，不經過 doctor，不給代號。

### 順手修的錯

- `doctor.Setup` 把 `git status` 跑不起來也說成「有變更」：改成照查到的代號說，跑不起來就說跑不起來，附原文。
- 寫入權限問不到帳號時，事實的 `login` 是空的，不是英文的「the current gh account」。
- GitHub 上的 repository 改問 `nameWithOwner`（`owner/name`），和寫入權限問的同一個。
- doctor 數 GitHub 標籤、`reset` 改標籤時，`gh` 在工作台所在的資料夾跑，問到的不是那個專案的 repo：改成在專案的資料夾跑。
- 實測時找到的：停止建立執行環境回 500。`taskkill /T` 在樹裡有一個程序剛好自己結束時（建置的 docker 那一刻做完）整個回錯（exit 255），其實都停了。`killTree` 先記下整棵樹，`taskkill` 回錯時看樹裡還有沒有程序在跑，都不在了就是停下來了；還有在跑的，錯誤寫出是哪幾個。執行頁的「立刻停」用的是同一個函式。

## 頁面說的話（web）

- `web/src/lib/checks.ts`：每一項檢查的中文名稱；每一種結果一個函式，用事實寫出一句話；處理方式（見下表）。
- 目錄的檔案：`internal/doctor` 的測試把 `healthcheck.Catalog()` 寫成 `web/src/lib/checks.catalog.json`。不一致就失敗，`go test ./internal/doctor -run Catalog -update` 重寫。
- vitest 拿那個檔對頁面的話：
  - 每一項都有名稱，每一種結果都有話；
  - 沒有目錄外的話；
  - 函式只讀它宣告的事實：用 Proxy 讀到沒宣告的就丟錯。
- 列表的事實（用 agy 的角色、用某一家的角色）給代號，頁面換成中文的角色名。

## 執行頁的「開工前要先處理」

- 列的就是擋住開工的那幾項：錯誤，加上沒 commit 的變更。每一項說自己查到什麼、怎麼處理。拿掉寫死的「Git Status 沒過」那句。
- 開工按鈕上面那句：「開工前還有 N 項要先處理，處理好才能開始。」
- 健康檢查頁和執行頁用同一個元件（`Checks`）。拿掉健康檢查頁底下「各項檢查的說明目前是英文」那句。

## 頁面做得到的處理

| 查到 | 頁面上 |
|---|---|
| 執行環境沒建（容器模式） | 「建立執行環境」：工作台在背景跑 `awkit image build`，即時顯示輸出，可以停止；建完自動重新檢查。另外說明可以改成 `isolation: host`，但那樣不隔離檔案和網路，不建議 |
| Docker 沒在跑 | 說要先打開 Docker Desktop，等它啟動好再按「重新檢查」 |
| 沒有 remote、整合分支不在 origin | 「連上 GitHub」頁（已有，改用代號判斷） |
| gh、Claude Code、agy 沒裝 | 安裝的網址；裝好後重新檢查 |
| gh 沒登入 | 在終端機執行 `gh auth login`（要在瀏覽器登入，頁面代勞不了） |
| 設定檔錯誤 | 原文，加上到設定頁的連結 |
| 有沒 commit 的變更 | 列出是哪些檔案。議會寫的文件，到規劃頁按「核可」就會送進整合分支；其他的要自己 commit 或 stash |
| 之前留下、可以清的 | 每一項一個「清掉」按鈕，做 `awkit reset` 對那一項做的事；有一輪工作在跑時不清 |
| 專案的檔案放在舊位置、設定檔版本舊 | 在終端機執行 `awkit upgrade`（它會改專案的檔案，先用 `--dry-run` 看） |

### 建立執行環境

- `POST /api/projects/{id}/image/build`：用 `spawnAwkit` 跑 `awkit image build`，所以關掉工作台也不會停。輸出寫到 `.ai/logs/workbench-image.log`，程序記在 `.ai/state/workbench-image.json`（pid、開始的時間）。已經在建就回 409。
- `GET /api/projects/{id}/image`：
  - 正在建：記錄的程序還在（`kickoff.ProcessRunningSince` 防 pid 被重用）；
  - 建好了沒：直接問 docker（`container.StatusOf`），不另外記。
  - 建完卻沒建成就是失敗，輸出寫了原因。
- `POST /api/projects/{id}/image/stop`：結束那個程序，連同它叫起的 docker。
- 輸出用執行頁讀輸出的同一個端點，log 名稱是 `image`。

### 清掉之前留下的

- `POST /api/projects/{id}/health/clean`，帶那一項的 `clean_key`（doctor 給的 `CleanKey`）。照 `awkit reset` 對同一項做的事做：
  - `state`、`attempts`、`stop`、`lock`、`deprecated`、`temp`、`sessions`、`orphans`；
  - `label:review-failed` 把 GitHub 上那些工單的標籤改回 `pr-ready`。
- 不認得的 `clean_key` 回 400；有一輪工作在跑回 409。

## 驗證

- Go：
  - 每一項檢查的測試都對代號與事實；
  - `doctor.Setup` 每一個結果都有代號；
  - 目錄的檔案和 Go 一致；
  - 工作台：建立執行環境（假的 spawn 與 docker；在建、建好、建失敗、停止、重複按）；清掉（每一個 key、不認得的、工作在跑時）。
- vitest：目錄與頁面的話一一對上；執行頁的數量句；處理方式照代號出現。
- 真的 `awkit ui`，在專案外的測試專案，1366 與 390：
  - 執行環境沒建時，執行頁只列那一項，用中文說，沒有「Git Status」那句；
  - 按「建立執行環境」看到輸出、可以停、建完自動重新檢查。docker 用假的程式代替，不真的建 image；
  - 有沒 commit 的變更時列出檔案；
  - 健康檢查頁沒有英文的名稱與說明（工具的原文除外）；
  - 「清掉」做完那一項就不見了。
