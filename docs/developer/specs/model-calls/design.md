# AI 呼叫紀錄 — 設計

擁有者要的見 [`README.md`](README.md)。這份說怎麼做。

## 現在記了什麼（2026-12-08 盤點）

| 呼叫 AI 的地方 | 怎麼呼叫 | 現在記了什麼 |
|---|---|---|
| 執行者、審查、測試者、解衝突（engine） | `agent.Runner`，agent 模式：claude、codex、agy 的 CLI，在容器或這台電腦上 | 事件 `agent_run`：角色、後端、模型、effort、狀態、token、花費（claude、agy 有回報；codex 沒有）、時間、被擋下的工具次數。每一輪的資料夾只留 CLI 的回答（`answer.json`、codex 的 `events.jsonl`），提示詞沒有存。用了哪些工具：沒有 |
| 分診、注入的判讀者、內容審核與個資的讀者、白話指令 | `agent.Runner` 的單問模式（`provider`） | 同上的 `agent_run` 事件 |
| 議會：主持人、各角色、裁定、寫文件、照規則檢查與修正 | `council.Asking` → `provider`（預設 claude CLI） | 呼叫次數；每一步的時間寫在 `meeting.log`；提示詞與回答在會議的 `calls/`。token 與花費：`provider` 有回報，議會沒有留下 |
| 教訓提煉（`awkit lessons distill`） | `provider` | 沒有 |
| 多模型審查（`review.multi_model`，`reviewer.RunSecondaryReview`） | 直接跑 `claude --print` | 沒有 |
| `awkit provider try` | `provider` | 只印在畫面上 |
| `awkit classifier eval` | 判讀者，經 `agent.Runner` | `agent_run` 事件 |

`agent_run` 事件寫在那一輪的事件檔裡，只有引擎那段有。議會、提煉、多模型審查各記各的，有的什麼都沒記。所以沒有一個地方能回答「這個專案的 AI 花了多少、花在哪」。

## 做法

### 一筆紀錄

新套件 `internal/calls`。每一次呼叫 AI 寫兩筆：開始時一筆 `start`，結束時一筆 `call`。AI 在那次呼叫裡用的每一個工具，各寫一筆 `tool`。都是一行一個 JSON（JSON Lines），欄位固定，有版本號 `v`。

`call` 的欄位：

| 欄位 | 是什麼 |
|---|---|
| `v` | 紀錄格式的版本，現在是 `1` |
| `kind` | `call` |
| `id` | 這次呼叫的代號：時間加亂數，依時間排序（`20261208T233954.123Z-4f2a`）。`start` 與 `tool` 用它對回來 |
| `at`、`ended`、`ms` | 開始、結束的時間，花了幾毫秒 |
| `by` | 哪一個 awkit 程序：指令（`run`、`plan`、`ui`、`lessons`…）與 pid |
| `for` | 為了什麼（下一段） |
| `provider` | 誰回答：`claude`、`codex`、`agy`，或設定檔裡其他廠商的名稱 |
| `mode` | `agent`（會用工具、跑多輪）或 `question`（一問一答） |
| `model`、`effort` | 要求的模型與 effort；回答的一方說了實際的模型時，記在 `answered_by` |
| `status` | `ok`、`error`、`stopped`（被停下）、`timeout`、`budget`（花到上限） |
| `error` | 出錯時的原因 |
| `usage` | `input`、`cached`、`output` 的 token，`turns`（輪數），`usd`。`usd_known` 說回答的一方有沒有回報花費：codex 不回報，那時 `usd` 是未知，不是 0 |
| `tools` | 這次用了幾個工具、幾個被擋下、幾個失敗。明細在 `tool` 紀錄 |
| `prompt`、`answer` | 提示詞與回答：位元組數、sha256、存在哪個檔（下面「提示詞與回答」）。內容本身不放進紀錄 |

`for` 說這次呼叫是為了什麼，欄位依來源而定：

| `source` | 其他欄位 |
|---|---|
| `engine` | `run`（engine 的那一輪）、`issue`、`step`（線上的哪一步）、`role`（implementer、reviewer、tester、resolver、triage）、`try`（第幾次） |
| `council` | `plan`、`topic`、`step`（proposes、speaks、dispute、sums up、decision、documents、rules check、review…）、`role` |
| `guard` | `check`（judge、moderation、personal）、`issue`、`piece`（判讀的是哪一段的來源） |
| `interpret` | 工作台上那句話的代號 |
| `lessons` | `step`（distill） |
| `review` | `issue`、`pr`、`reviewer`（多模型審查的哪一位） |
| `try`、`eval` | `awkit provider try`、`awkit classifier eval` |

呼叫的地方用 `calls.With(ctx, calls.For{…})` 把這些放進 `context`，下層的呼叫自己帶上，像 `guard.Scope` 那樣。

`tool` 的欄位：

| 欄位 | 是什麼 |
|---|---|
| `call`、`seq` | 屬於哪一次呼叫，是第幾個 |
| `at` | 何時（後端說了才有） |
| `tool` | 工具名稱：`Bash`、`Read`、`Edit`、`Write`、`Grep`、`WebFetch`…；codex 的 `command_execution`、`file_change`、`mcp_tool_call`、`web_search` 對到同一套名稱，原名留在 `native` |
| `input` | 工具的輸入，挑出看得懂的欄位：指令、檔案路徑、搜尋的字、網址；其他工具放原本的 JSON。每個欄位最多 4 KB，遮掉憑證與個資（下面「遮掉什麼」） |
| `status` | `ok`、`error`、`denied`（被政策擋下，`denied_by` 說是哪條規則） |
| `result_bytes`、`exit` | 結果多大；指令的結束碼 |
| `error` | 失敗時，結果的前 500 字（遮過） |

`start` 只有 `id`、`at`、`by`、`for`、`provider`、`mode`、`model`。有 `start` 沒有 `call` 的，就是還在跑，或跑到一半程序沒了。工作台靠它知道現在在做哪一步。

### 存在哪裡

`.ai/state/calls/<日期>/<程序開始的時間>-<pid>.jsonl`：一個程序一個檔，不同程序（平行的工作線、會議、工作台）不會寫到同一個檔，不必加鎖。同一個程序裡，寫入一次一行，有鎖。`.ai/state/` 本來就不進 git。

讀的時候把 `calls/` 底下全部讀進來，依時間排序。

### 提示詞與回答

紀錄只放大小、雜湊與檔案位置，不放內容：提示詞裡可能有專案的程式碼與資料，回答也是。內容存成檔案，和現在一樣只在這台電腦上：

- 議會：照舊在會議的 `calls/NNN-….md`，紀錄指向它。
- 其他的（引擎各角色、判讀者、讀者、分診、白話指令、提煉、多模型審查、try）：存到 `.ai/state/calls/bodies/<日期>/<id>/`（`prompt.md`、`answer.txt`）。引擎每一輪的資料夾只有 CLI 的回答，沒有提示詞，所以也存在這裡。

不自動刪除。`awkit calls stats` 說紀錄與內容各佔多少空間；`awkit calls prune --before <日期>` 刪掉那天以前的。

### 呼叫的地方

都經過兩個入口，新的呼叫也只能從這兩個進來：

1. **`agent.Runner.Run`**（agent 模式與單問模式）：涵蓋引擎的各角色、分診、判讀者、讀者、白話指令、`classifier eval`。它本來就算好了用量，現在多寫 `start` 與 `call`；`agent_run` 事件多一個 `call` 欄位對回紀錄。
2. **`calls.Ask(ctx, provider, request)`**：包住 `provider.Ask`，給直接問 `provider` 的地方用：議會（`council.Asking`）、提煉、`awkit provider try`。`provider.Claude` 本來就回報 token 與花費，只是沒人留下。

多模型審查（`reviewer.runClaudeCLI`）改走 `provider.Claude` 經 `calls.Ask`，不再自己跑 `claude`，也就有了用量。

加一個測試掃整個 repo：`provider.*.Ask` 與執行 `claude`、`codex`、`agy` 的地方，只能在這兩個入口與各後端的檔案裡，在別處出現就失敗。之後新增的呼叫，一定要經過紀錄。

### 工具使用

三種後端各自的來源：

- **claude**：改用 `--output-format stream-json --verbose`。每一行是一個事件：AI 的 `tool_use`（工具與輸入）、`tool_result`（成功或失敗、內容），最後一行是和現在一樣的 `result`（用量、花費、被擋下的工具）。讀最後一行的方式不變，前面的行變成 `tool` 紀錄。
- **codex**：`codex exec --json` 本來就存成 `events.jsonl`，現在只讀了用量與最後的回答。`item.started`／`item.completed` 的 `command_execution`（指令、結束碼）、`file_change`（哪些檔、怎麼改）、`mcp_tool_call`、`web_search` 變成 `tool` 紀錄。
- **agy**：命令政策的 hook 留下的 `checked` 紀錄（每一個問過政策的工具與答案）變成 `tool` 紀錄。agy 不回報結果，`status` 只有 `ok` 或 `denied`。

工具紀錄在那次呼叫結束時寫。容器裡的 CLI 的輸出本來就在結束時才拿到；邊跑邊寫留到之後。

### 遮掉什麼

工具的輸入與錯誤訊息寫進紀錄前，用 `guard.Redact` 遮掉憑證與個資（寫到 GitHub 前用的同一套規則：各家的 API key、私鑰、JWT、信用卡號、身分證號、email、電話）。遮了幾處記在那筆的 `redacted`。

### 查與分析：`awkit calls`

- `awkit calls list`：依時間列出，可篩選：
  - `--since`、`--until`
  - `--source`、`--plan`、`--issue`、`--role`、`--model`、`--provider`
  - `--status`
  - `--min-usd`
- `awkit calls show <id>`：一次呼叫的全部欄位、它的工具，以及提示詞與回答的檔案。
- `awkit calls stats --by source|role|model|provider|day|plan|issue|tool`：次數、token、花費（已知的加總，未知的另計次數）、時間、錯誤率、工具次數。
- `awkit calls prune --before <日期>`。
- 都有 `--json`：`list` 輸出原本的 JSON Lines，`stats` 輸出一個 JSON，給別的工具（試算表、jq、DuckDB）分析。

### 工作台

- 新頁面「AI 呼叫」：
  - 上面是加總：今天、這一輪、某一場會。
  - 下面是一次一列的清單，篩選和 `awkit calls list` 一樣。
  - 點開一列，看它的工具、花費，以及提示詞與回答。
- 規劃的會議頁：
  - 顯示到目前花了多少錢、多少時間。
  - 顯示現在在做哪一步，從最新一筆 `start` 來；寫文件、照規則檢查、修正時也會動，不再停在「寫文件」。
  - 列出每一步花了多少。
- 執行頁與工單側欄的用量，連到這一頁，篩選帶好。

### 實作（M1，2026-12-09）

照設計做，以下是和設計不同、或設計沒寫到的地方。

- **引擎的提示詞原本沒有存**：設計寫錯了，以為每一輪的資料夾有提示詞（上面已改正）。現在引擎各角色的提示詞與回答也存到 `bodies/`。
- **一次 try 一筆**：`agent.Runner` 的回答不合格式、再問一次時，每一次都是一筆，`for.try` 從 1 數起，不合格的那筆 `status` 是 `error`，原因寫在 `error`。`agent_run` 事件多一個 `calls`，列出那一輪的每一筆。
- **角色說自己是哪一部分**：呼叫的一方沒說 `source` 時，`agent.Runner` 依角色補上：judge 是 `guard`、interpreter 是 `interpret`、distiller 是 `lessons`，其餘是 `engine`。函式庫用 `calls.Default` 補它知道的，呼叫的一方用 `calls.With` 說的優先，所以 `awkit classifier eval` 經過判讀者，記成 `eval` 而不是 `guard`。
- **盤點漏掉的兩處，也接上了**：
  - `egress` 為了讓 agy 經過 proxy 出示登入，會問 agy 一個字。記成 `source: login`，專案由 sandbox 告訴它。
  - `awkit classifier try|eval`、`awkit moderation try|eval` 原本只有專案的事件，現在都記到所在的專案（`try`、`eval`）。
- **多模型審查**改走 `provider.Claude`：它拿的是 CLI 的 JSON 結果，答案的文字一樣，多了用量與花費。
- **議會的步驟**：`for.step` 是議會自己的步驟名稱（`topic scope-and-audience documents skeptic`），`topic` 與 `role` 從裡面讀出來：`topic` 是 `topic` 後面那個字，`role` 是第一個符合名冊角色（或 moderator）的字。
- **接著開會時的次數**：議會的呼叫次數每一輪從 0 算，紀錄裡是全部的，`awkit calls --plan <id>` 看得到整場。
- **`awkit calls`**：選項可以放在 id 後面（`awkit calls show <id> --json`）；`list` 沒說的時候只列最後 50 筆。
- **還沒做的**在 M2、M3：工具的紀錄、工作台的頁面與會議頁的花費。`tools` 現在只有 `denied`（Claude 回報的被擋下次數）。

驗證：

- `internal/calls`：開始與結束、一天一個資料夾、內容存在 bodies 或指向別處、沒有專案時不寫、`With` 與 `Default`、錯誤訊息遮掉金鑰、Claude 的 0 元算已知、codex 的未知、還在跑與不見了、`Ask` 的成功／出錯／被停下／逾時、篩選與加總、`Find` 用開頭找、`prune` 與 `size`、40 個同時寫、被截斷的一行。
- 掃 repo：在入口以外啟動模型的 CLI 或直接問 provider 就失敗；名單上的地方不見了也失敗。
- `agent.Runner`：兩次 try 兩筆（第一筆是格式不對）、呼叫的一方說的 `source` 留著、角色補上的 `source`、各種結束方式（出錯、花到上限、超過上限、不是 JSON）、provider 的呼叫與回答的模型。
- 議會：一次呼叫記下 plan、topic、step、role、用量，指向會議自己的檔，不另存一份；主持人的步驟。
- `awkit calls` 的 list（文字、`--json`、篩選、`running`／`lost`、最後 50 筆）、show（文字、`--json`、找不到、沒給 id）、stats（依角色、`--json` 的總計與空間、不認得的 key）、prune、用法錯誤、`--since` 的各種寫法。

## 不做的

- 紀錄裡放提示詞或回答的內容：只放位置與雜湊。內容檔照現在的做法留在這台電腦上。
- 把紀錄送到任何外部服務：紀錄只在 `.ai/state/calls/`。
- 邊跑邊寫工具紀錄（見上）。
- 改變 `agent_run` 事件與預算的算法：預算照舊從 `agent.Runner` 算。

## 驗證

- `internal/calls`：
  - 寫與讀、程序各寫各的檔、一行一筆、版本號。
  - 篩選、加總，未知花費另計。
  - 遮罩。
  - prune。
- 每一個入口：用替身的 provider 與 CLI，確認 `start` 與 `call` 都寫了、`for` 帶對了、失敗與被停下也有紀錄。
- 掃 repo 的測試：在入口以外呼叫 AI 就失敗。
- 工具：claude 的 stream-json、codex 的 events、agy 的 checked 紀錄，各用一份真實格式的樣本，轉成 `tool` 紀錄，含被擋下與失敗。
- `awkit calls` 的每個子指令與 `--json`。
- 工作台：真的 `awkit ui`，兩種寬度。
- 真的跑一次：在擁有者的測試專案（`D:\projects\beta-tennis`）會議開完之後，用一場小會與一輪 engine 對照紀錄與 CLI 回報的花費。要先問擁有者。

## 待量

- `claude --output-format stream-json --verbose` 在 `--json-schema` 時，最後一行的 `result` 是否和 `json` 格式一樣帶 `structured_output`；`--max-budget-usd` 花完時最後一行長什麼樣。要用真的 CLI 量一次（一次很小的呼叫），量之前先問擁有者。
- codex 各種 `item` 的欄位，以這台電腦上 codex 的版本為準：拿現有 `events.jsonl` 的樣本對。

### 實作（M3，2026-12-14）

擁有者問「現在每個議會角色的耗時、使用的 token 量、tool use 等，在哪裡可以看到？」，我說要做之後他問「在哪？我沒看到阿」：M3 在那之後做。照設計做，以下是和設計不同、或設計沒寫到的地方。

- **伺服器**：`GET /api/projects/{id}/calls`（新的在前、最多 `limit` 筆、全部符合的加總、篩選能選的值）、`/calls/stats?by=…`（分組與加總）、`/calls/{call}`（一次呼叫與它的問答檔，每個最多 512 KB；檔案只讀專案裡、紀錄指的那一個；不在了就說不在）。篩選的時間和 `awkit calls` 一樣讀（`calls.ParseWhen`，搬進 `internal/calls` 共用）。串流多一個 `calls` 區塊，`status` 區塊不再因為呼叫紀錄而動。
- **頁面**：側邊欄「AI 呼叫」（`#/p/<id>/calls`，`calls/plan/<plan>` 與 `calls/issue/<n>` 篩好）；會議頁的「這場會用的 AI」（開會中與開完都有）；執行頁與工單側欄連過來。設計說加總分「今天、這一輪、某一場會」：做成篩選（時間、規劃、工單），加總跟著篩選。
- **議會的步驟寫成白話**（`stepWords`）：議題與誰提案、發言、寫文件、對照規則，對辯第幾點第幾回合，照擁有者的話重審與重讀，排工單；原文寫在旁邊方便追查。
- **補的缺口**：
  - 照擁有者的話重審那一步，步驟名稱裡沒有角色代號，紀錄沒記到是誰答：現在記成裁定的角色（`calls.With` 帶角色）。2026-12-14 之前的紀錄照舊是「沒有記到」。
  - 沒有好好結束、也沒有回報用量的呼叫（被停下、逾時、程序被結束），紀錄原本寫成用了 0、花了 $0：現在不寫用量，算「金額不明」；舊紀錄讀的時候照同一個規則。進行中與中斷的呼叫在加總裡也算「金額不明」、時間不明。
- **工具**（M2）還沒做：頁面已經有「工具」一欄，M2 做完就有數字。

驗證：
- Go：`/calls` 的清單、加總、篩選（規劃、工單＋結果、`limit`、`since`、錯的時間與工單）、選項；`/calls/stats` 依角色、不收的分組；`/calls/{id}` 議會的一份檔、工單的問與答、找不到、檔案不在；重審那一步記成裁定的角色；沒回報用量的失敗呼叫沒有用量、有回報的保留。
- 網頁：時間、token、金額、加總的不明、進行中的時間、為了什麼、篩選的網址、步驟的白話（含英文角色名稱與中文之間的空格）。
- 真的 `awkit ui`，用擁有者 beta-tennis 那場會的紀錄複本（5 次呼叫、$2.16，其中 2 次是我結束會議時被打斷、1 次中斷），1366 與 390，39 項全過：側邊欄有「AI 呼叫」；加總 5 次、$2.16、38 分；5 筆依新到舊；依角色與依步驟（「照你的話重審決策（W3–W19）」）；只看出錯的 2 筆、清除篩選；點開 12 分 31 秒那次看到 $1.27 與會議自己的問答檔；會議頁的「這場會用的 AI」有 $2.16、5 次、每個角色與每一步，「每一次」打開篩好這場會的頁面；兩種寬度都沒有超出畫面（窄的時候分組改成清單）。

### 格式第 2 版（2026-12-14，[議會的時間](../council-time/design.md) T2）

擁有者問「看了記錄之後可以清楚知道哪裡可能可以加強或改善」，`v` 改成 `2`（第 1 版照舊讀得懂，缺的就是不知道）：
- `call` 多 `usage.thinking`、`phases`、`files`；新的一種紀錄 `outcome`。欄位見 council-time 的設計。
- `awkit calls stats --by kind`、`awkit calls findings`；工作台的頁面多「可以改善的地方」與時間軸。
- 進行中與否：原本只看 pid 還在不在，pid 被系統給了新的程序時，中斷的呼叫會一直顯示「進行中」（實測時遇到：舊紀錄的 pid 被別的程序拿到，顯示跑了 3 小時 32 分）。現在看那個程序是不是在呼叫開始之前就在跑（`kickoff.ProcessRunningSince`）。工作台判斷會議、核可、設定、放上 GitHub 是否還在跑也改用它。
- 工具的紀錄（M2）接在這之後做，用同一版格式。
