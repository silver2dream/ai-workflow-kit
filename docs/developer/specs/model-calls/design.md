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

工具紀錄在那次呼叫結束時寫。容器裡的 CLI 的輸出本來就在結束時才拿到；邊跑邊寫留到之後。（M2 改成邊跑邊寫，見「設計與實作（M2）」。）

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
- 邊跑邊寫工具紀錄（見上）。M2 改成做了，見「設計與實作（M2）」。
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

M2 量過了（2026-12-14），結果在「設計與實作（M2）」。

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

### 設計與實作（M2，2026-12-14）

擁有者 2026-12-14 同意實跑量 Claude 的格式，並要求「T2和M2 都正確實作……要生產級別的方案，不許留技術債、不接受 workaround、不接受 fast-path」。

上面「工具使用」一節的做法照舊。以下是量過之後定下的細節；和原設計不同的地方，各自另外說明。

**量到的格式**

claude 2.1.332，三次很小的呼叫。樣本存在 `internal/claudecli/testdata/`，已經去掉這台電腦的路徑與工作階段的 id。

- 工具呼叫在 `assistant` 事件的 `tool_use` 區塊：`id`、`name`、`input`，事件帶 `timestamp`。
- 工具的結果在 `user` 事件的 `tool_result` 區塊：`tool_use_id`、`is_error`、`content`，事件帶 `timestamp`。
  - `tool_result_meta` 說權限怎麼決定：`permission_decision.decision` 是 `accept` 或 `reject`，`reason_type` 說原因（`rule`、`mode`、`hook`）。
  - `tool_use_result` 是 CLI 讀到的結果，例如指令的 `stdout`、讀到的檔案內容。
- 規則與模式擋下的工具，另有一個 `system` 事件 `permission_denied`，帶 `tool_use_id` 與 `message`。
- hook 擋下的工具沒有那個事件。CLI 給模型的訊息是 `PreToolUse:<工具> hook error: [<hook 的指令>]: <hook 說的>`；擋法是 awkit 的指令政策用的結束碼 2。
- 要求固定格式時，答案是經 CLI 自己的工具 `StructuredOutput` 交回的。那是答案，不是角色用的工具，不記成工具。
- 子代理（`Task`）的事件帶 `parent_tool_use_id`。角色現在都沒有 `Task`；萬一有，照樣記，`parent` 說它在哪個工具呼叫底下。
- 預算花完時，最後一行是 `subtype: error_max_budget_usd`，結束碼 1；回答在 `--json-schema` 時照樣帶 `structured_output`。這兩件是原本「待量」裡的。

codex（0.177.4，用這台電腦上真的跑過的 `events.jsonl`）：
- `item.started`／`item.completed` 的 `command_execution` 有 `command`、`aggregated_output`、`exit_code`、`status`（`in_progress`、`completed`、`failed`、`declined`）。
- **事件沒有時間。**
- `file_change`（`changes` 的 `path` 與 `kind`）、`mcp_tool_call`（`server`、`tool`、`status`）、`web_search`（`query`）是照 codex 的 exec 事件格式讀的。這台電腦的樣本裡沒有它們；擁有者的 Codex 目前沒有額度，不能實跑。

agy（5.2b 量過的）：
- `step_update` 的 `step_type: tool` 有 `step_index`、`tool_name`、`state`（`ACTIVE`、`DONE`、`ERROR`）。
- **工具的參數不在輸出裡**，只在 hook 收到的輸入（`toolCall.args`）。

**每個工具一筆，邊跑邊寫**

和原設計不同：原設計是在那次呼叫結束時寫，邊跑邊寫留到之後。改的原因：
- 擁有者要知道「寫了多久」、執行者「現在在做什麼」，所以工具的時間要準，跑到一半的工具也要看得到。
- 程序在一次呼叫中途被結束時，如果結束時才寫，就什麼都沒留下。

做法：
- `agent.Runner` 讀 CLI 輸出時，同時把每一行一到就交給那個後端的讀法（`watch.go` 的 `watcher`：`claudeWatcher`、`codexWatcher`、`agyWatcher`）。整份輸出照樣留著，讀結果用。容器裡的 CLI 經 `docker exec`，一樣邊跑邊輸出。
- 工具開始時寫一行 `tool`（`status: running`），結束時再寫一行，`call` 與 `seq` 相同。讀的時候後面那行蓋過前面那行，和 `start`／`call` 一樣。
- 工具的時間：
  - claude 用事件自己的 `timestamp`，從送出工具呼叫算到結果回來。
  - codex 的事件沒有時間，用 awkit 讀到那一行的時間。
  - agy 用讀到 `ACTIVE` 那一行，和讀到 `DONE` 或 `ERROR` 那一行的時間。agy 的參數只在 hook 的紀錄裡，所以 agy 的工具在呼叫結束時才寫，時間照樣是讀到那一行時記下的。參數用 `step` 從 hook 的紀錄對回去：`agycli.Checked` 多記 `input` 與 `why`。
- 呼叫結束時還是 `running` 的工具，寫成 `stopped`（呼叫被停下）或 `lost`（看不到它的結果）。
- 讀的時候，那次呼叫已經不在跑了（結束了，或程序不在了），還寫著 `running` 的工具就算 `lost`。

**`tool` 的欄位**

原設計的欄位，再加三個（標「加的」）：
- `call`、`seq`：屬於哪一次呼叫、是第幾個。
- `at`、`ended`、`ms`：開始、結束、花了多久（加的）。
- `tool`：Claude 的名稱照用，其他後端對到同一套名稱，原名放在 `native`：
  - codex：`command_execution` 對 `Bash`，`file_change` 對 `Edit`（一個檔一筆），`mcp_tool_call` 對 `MCP`，`web_search` 對 `WebSearch`；
  - agy：`read_file` 對 `Read`，`write_file` 對 `Write`，`edit_file` 對 `Edit`，`run_command` 對 `Bash`，`list_dir` 對 `LS`，`grep_search` 對 `Grep`。
- `input`：看得懂的欄位，`command`、`path`、`pattern`、`url`、`query`。三家各自的參數名稱都對到這幾個；都對不到的工具，放它原本的 JSON。每個最多 4 KB，經 `guard.Redact` 遮掉憑證與個資。
- `status`：`running`、`ok`、`error`、`denied`、`stopped`、`lost`。`denied_by` 說是哪個機制擋的：
  - `rule`、`mode`：Claude Code 的權限規則與權限模式；
  - `hook`：awkit 指令政策的 hook；
  - `policy`：agy 的 hook 問過的指令政策；
  - `sandbox`：codex 的沙盒（`declined`）。
- `result_bytes`、`exit`：結果多大、指令的結束碼。
- `error`：失敗或被擋時說了什麼，最多 500 字，遮過。hook 擋下的只留 hook 自己說的：CLI 加在前面的字和 hook 的指令都不是原因，而且指令是這台電腦的路徑，太長時會把原因擠出 500 字。
- `parent`：子代理的工具在哪個工具呼叫底下（加的）。

**一次呼叫的 `tools`**

由同一份讀法算：用了幾個、幾個被擋、幾個失敗（`calls.Summary`）。原本只有 claude 的被擋次數。

**讀**

`calls.ToolsOf(root, records)` 只讀這幾次呼叫的工具。沒有呼叫就沒有工具：篩選下來沒有任何呼叫時，不會變成讀出所有呼叫的工具。

每一行都當成 JSON 讀，看 `kind` 判斷是不是工具的。不用比對字串來略過：別的寫法（例如 JSON 裡多了空格）一樣讀得到。

**輸出太長**

claude 的事件含工具的結果（例如讀到的檔案內容），一次執行的輸出可能很大。原本的 `limitedBuffer` 只留前 32 MB，可是結果那一行在最後，會被丟掉。現在留前 32 MB 與最後 8 MB，中間用一行說明省略了多少。

存下的檔：claude 的 `events.jsonl`（留下的事件），與 `answer.json`（結果那一行，和原本一樣）。

**查與分析**

`awkit calls`：
- `show <id>` 列出它的工具：第幾個、時間、名稱、花了多久、結果（被擋的寫是誰擋的，指令寫結束碼）、對象，以及失敗或被擋時說了什麼。
- `stats --by tool|command|path`：每個工具、指令或檔案用了幾次、在幾次呼叫裡、失敗幾次、被擋幾次、共多久、最久一次多久。最久的排前面。
- 指令照它跑的程式加子指令來分，例如 `go test`、`npm run`、`git push`。前面包的殼（`bash -lc`、`powershell -Command`）去掉。串起來的指令（`a && b`、`a; b`、`a | b`）取第一個不是 `cd`、`export`、`set` 的（`calls.CommandHead`）。
- `findings` 多四種規則，見下表。

工作台：
- 一次呼叫打開時，列出「用了哪些工具」：一行說共幾次、失敗與被擋幾次、共多久；每個工具一列，可以切「照順序」或「最久的在前」；超過 40 個時先列 40 個，「再顯示」列出其餘的。進行中的呼叫打開時，跟著紀錄更新。
- 進行中的呼叫，清單那一列說它「正在用」哪個工具、對象、跑了多久（`/calls` 的 `now`）。
- 「加起來看」多三種分組：呼叫裡用的工具，依工具、指令、檔案（`GET /calls/tools?by=`，跟著頁面的篩選）。
- 「可以改善的地方」多四種規則（`calls.Findings` 收工具的紀錄）：

| 種類 | 什麼時候列出來 | 給的建議 |
|---|---|---|
| `slow tool` | 同一個指令或工具，有一次超過 2 分鐘 | 測試只跑跟改動有關的，建置用快取 |
| `failing tool` | 同一個指令或工具失敗 3 次以上 | 看它說的錯誤：環境少了工具，或指令寫錯 |
| `denied tool` | 被擋下的指令或工具 | 在給它的指示裡說清楚不能做，或該怎麼做 |
| `reread file` | 同一次呼叫讀同一個檔 5 次以上 | 要用的部分直接放進題目 |

工具的規則不算花費：工具本身不花錢，時間已經算在呼叫裡。

議會的呼叫沒有工具，所以會議頁「這場會用的 AI」不列工具。

**驗證**

- claude：三份實測樣本轉成工具紀錄。內容有讀檔、指令成功、兩個被擋（規則與模式各一）、hook 擋的指令、grep；時間是事件的時間差；`StructuredOutput` 不算工具；hook 擋下的只留 hook 說的。
- codex：這台電腦真的跑過的 `events.jsonl`，8 個指令，有結束碼，時間是讀到的時間差。`file_change`、`web_search`、沙盒擋下的指令，照格式各合成一筆。
- agy：5.2b 的步驟格式，加上 hook 的紀錄，參數對得回去；呼叫被停下時，跑到一半的工具是 `stopped`。
- 邊跑邊寫：一個假 CLI 慢慢輸出事件。呼叫還沒結束時，紀錄裡已經有 `running` 的工具；結束後是 `ok`，花了多久照事件的時間；呼叫被停下時是 `stopped`。
- 輸出超過 32 MB 時，結果那一行還在。
- `ToolsOf`：
  - 只讀問的那幾次呼叫的；
  - 沒有呼叫就沒有工具；
  - 程序不在了，工具算 `lost`；
  - JSON 多了空格一樣讀得到。
- 工作台的 Go 測試：一次呼叫的工具、`now`、四種規則、三種分組、沒有呼叫的篩選、程序不在了。
- `awkit calls show`、`stats --by command|path|tool`、`findings`：工具的規則不寫花費。
- 網頁：工具的對象、時間、一行總結、四種規則的白話。
- 真的 `awkit ui`，用擁有者的規劃複本，加上一份工具的紀錄，1366 與 390 兩種寬度都跑，74 項全過：
  - 工單 7 的四種規則與原因；
  - 「看這 1 次」打開執行者的呼叫，15 個工具；被擋的寫「被擋下：指令政策」與原因，失敗的寫結束碼 127 與錯誤；
  - 「最久的在前」第一個是 5 分 12 秒的測試，「照順序」切回來；
  - 測試者的 45 個工具先列 40 個，「再顯示 5 個」列出其餘；
  - 依指令（`go test` 在最前）、依檔案（`lane.go` 6 次）、依工具分組，再切回依角色；
  - 工單 8 進行中的呼叫「正在用 Bash」，時間在走，打開看到跑到一半的測試；
  - 兩種寬度都沒有超出畫面，沒有主控台錯誤。
- 真的 `claude`（haiku，在專案外的暫存資料夾；`TestRealCLIs` 的 claude 部分，`AWKIT_REAL_AGENTS` 指向這份程式碼建的 awkit）。先跑一次（五次小呼叫），改了 hook 的原因之後，再跑執行者那一次；有回報金額的每次都不到 $0.004：
  - 審查者讀 `notes.txt`：一筆 `Read`，244 毫秒，34 bytes；
  - 審查者被要求寫檔：它沒有 `Write`，紀錄是 `error`，原因是 CLI 說的「No such tool available: Write」；它接著用 `Glob` 找檔；
  - 執行者跑 `echo measured`：`ok`，609 毫秒；接著 `git push origin main` 被指令政策擋下，`denied_by: hook`，原因是「AWK guard: git push is the engine's to do, not an agent's (tool-policy/1#git-push)…」；
  - 呼叫的 `tools` 與紀錄裡的工具數一致。

  實跑之前，hook 擋下的原因前面是 CLI 的字和 hook 的整行指令（含這台電腦的路徑），是看了這次的紀錄才改成只留原因的。
