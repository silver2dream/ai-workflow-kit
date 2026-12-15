# 架構

`awkit` 本身怎麼做的。對象是要改 AWK 的人；用 AWK 的人看 [開始使用](../user/getting-started.md) 就夠了。

---

## 一句話

**模型做判斷，程式做決定。** 寫程式、審查、辯論交給模型；「下一步做什麼」「這算不算通過」「能不能合併」由 Go 程式依 GitHub 上的狀態與實際跑出來的結果決定。模型交回來的是表單，不是結論。

派工的是 awkit 自己的 engine（Go 程式）；模型扮演的角色都是外部的 CLI：

| 角色 | 誰扮演 | 做什麼 | 不做什麼 |
|---|---|---|---|
| Engine | awkit（`awkit run`） | 依線的狀態決定下一步，派工、送審、解衝突、合併，把線投影成標籤 | 不寫程式、不審查內容 |
| Implementer（執行者） | engine 啟動的 `codex` 或 `claude`（`agents.implementer`） | 在自己的 worktree 裡改檔案、跑驗證 | 不碰 git、不開 pull request（engine 檢查後才做） |
| Reviewer | engine 啟動的唯讀審查者（`agents.reviewer`，預設 Claude Code） | 讀 diff 與 engine 跑的測試結果，交一份結構化的審查 | 不決定合併（`reviewer.SubmitReview` 驗證之後決定；engine 的路上，通過的進合併佇列） |
| Resolver | engine 啟動的解衝突者（`agents.resolver`） | 在 rebase 停住的 worktree 裡只改衝突的檔案 | 不 commit、不 push（engine 檢查後才做） |
| Tester（測試者） | engine 啟動的 `claude` 或 `codex`（`agents.tester`，預設 Claude Code），只在 `review.jittest.enabled` 打開時 | 審查前在那張工單的 worktree 裡替這次的改動另寫幾個新的測試檔 | 不改既有的檔、不碰 git；通過與否由 engine 自己再跑一次決定，寫的測試不進 pull request |

原本派工的是一個 LLM 主控：一個 Claude Code session 照 skill 的迴圈呼叫 awkit 的指令，審查與解衝突交給它的 subagent。engine 成為預設之後，它在 [Agent Engine](specs/agent-engine/README.md) 5.5 拿掉了，連同它的指令、skill、subagent 與影子比對；`AWKIT_ENGINE=principal` 時 `awkit run` 不啟動，並說明原因。

規劃是另一條線：`awkit plan` 由程式主持一場會議，每個角色只回答一個問題、交回一段文字；寫檔的只有程式。

## 兩條流程

```
awkit plan "…"
  └─ council.Run：主持人排議程（agenda.yaml；--review-agenda 時停下等擁有者看）→ 問擁有者（--ask，或 --ask-in-workbench 停下等回答）→ 逐議題 → 里程碑與第一個里程碑的票
     每一步之間的停點（point）：要暫停就停；擁有者說的話在這裡收進來，已有裁定時決策角色先重審全部決策、受影響文件整份重看（review.go）
       每個議題：主講提方案 → 其他角色依序發言、提異議 → 對辯 → 主持人整理 → 裁定（寫進 decisions.md）→ 擁有者寫文件
       文件：每個角色照對它的檔案生效的規則寫（internal/rules）→ 對照規則檢查 → 擁有者修一次 → 讀者回答哪幾點還在
       遊戲資料（有 luban.conf 時，internal/gamedata）：先寫表、再寫文字（告知缺的鍵）→ 檢查 → 擁有者修一次 → 還找得到的記錄
       寫出各角色的文件、docs/decisions.md、docs/plans/<plan>/{minutes.md,tickets.yaml}；寫了遊戲資料時加 copy.md、tables.md
awkit plan approve <plan>
  └─ council.Approve → task.CreateTask：每張票一個 GitHub issue（ai-task 標籤 + awk-ticket 區塊）

awkit run
  ├─ kickoff：啟動前的檢查（PreflightChecker.steps）、lock、建立標籤、清掉上次的 STOP 標記
  └─ engine.Serve：run 檔的心跳（同時在跑的每一步）、收件匣的停止指令；迴圈（Engine.Run）一輪一輪做，
     開始時、每有一步做完時、收件匣的指令動了線時各一輪：
       Reconcile                 → 人在 GitHub 上做的事轉成線的轉換、匯入新票（正在跑的線不碰）
       收件匣（停止以外）          → 核可、暫停、取消、補說明、優先、一起做、先別合併、同時做幾步（command.go）
       Precheck（analyzer）       → 停止、輪數
       合併佇列的第一張 → 手上的線 → Candidates（analyzer） → 能開始的都開始：最多 engine.max_parallel 步、
                                    各 backend 最多 engine.max_per_backend 步；合併一次一個，不佔名額
       每一步在自己的 goroutine 裡跑，做完交回迴圈：
         ├─ dispatch_worker → ImplementStep：worktree → implementer 寫 → engine 檢查、驗證、commit、push、開 PR
         ├─ check_result    → ImplementStep.Check：上一個 engine 派出去、沒有交回的，重寫一次
         ├─ review_pr       → ReviewStep：engine 跑測試 → 唯讀的 reviewer → reviewer.SubmitReview（驗證；通過就核准、進合併佇列，或退回）
         ├─ merge_pr        → MergeStep：rebase → 不是核准的 commit 就重驗（diff 政策、測試）→ push → 等 CI
         │                    → 維護者的審查 → gh pr merge --match-head-commit → reviewer.AfterMerge
         ├─ dispatch_worker（解衝突）→ ResolveStep：engine rebase → resolver 改檔 → engine 檢查、push（佇列來的回佇列）
         ├─ none（把一條線交給人）→ 只轉那條線，這一輪接著決定
         └─ none / all_complete（整輪停止，或沒有別的可做）→ workflow.StopWorkflow（寫 STOP 標記與報告；還有線等人時原因是「需要你」）
       每個轉換寫進事件（events/engine.jsonl），再把工單的標籤改成線的投影
       AWK 自己下的 git 指令都先拿 repo 的鎖（gitlock），同時跑的線不會同時改主 repo 的 refs 與設定
```

`awkit run` 最後用 `workflow.EndingFor(reason)` 把停止原因講成人話；工作做完或人要求停下是結束碼 0，其餘是 1。

## 狀態在哪裡

| 狀態 | 放在哪 | 誰寫 |
|---|---|---|
| 有哪些工作、各走到哪一步 | engine 的線：轉換在 `.ai/state/events/engine.jsonl`，快照在 `.ai/state/engine/lanes/`；GitHub 的標籤是線的投影 | `engine` |
| engine 的 run 與收件匣 | `.ai/state/engine/run.json`、`inbox/`、`outbox/` | `engine` |
| 一張票每次派給 agent 的內容與它的答案、上一次沒過的原因 | `.ai/state/engine/runs/<N>/` | `engine` |
| 發生過的每件事 | `.ai/state/events/`（`awkit events` 讀） | `trace` |
| 迴圈次數、STOP 標記、lock | `.ai/state/` | `analyzer`、`stopmark`、`kickoff` |
| 審查紀錄與教訓 | `.ai/state/review_feedback.jsonl`、`lessons.json` | `reviewer`、`lessons` |
| 一場規劃的每次模型呼叫，以及會議走到哪（`live.json`）、逐句紀錄（`transcript.jsonl`）、整理成資料的紀錄（`record.json`）、擁有者說的話（`owner.jsonl`）與暫停、議程、提問的標記、核可走到哪（`approval.json`） | `.ai/state/council/<plan>/` | `council`；擁有者的話與標記由 `awkit plan say`、`pause` 與工作台寫 |

engine 當掉重開，線從事件重建，接著做手上那一步。`.ai/state/` 整個被 git 忽略。

標籤就是狀態機：

| 標籤 | 意思 | 接下來 |
|---|---|---|
| `ai-task` | 一張票；沒有其他標籤時可以派工 | 派工 → `in-progress` |
| `in-progress` | 執行者在做 | 開了 pull request → `pr-ready`；失敗 → 拿掉標籤、下一輪重派，次數用完（`escalation.retry_count`）→ `worker-failed`；不需要改任何東西 → `completed` |
| `pr-ready` | 等審查 | 通過且 CI 通過 → 合併佇列合併、關閉 issue；要求修改 → 回到只有 `ai-task`，執行者帶著意見重做；證據不符或 CI 沒過 → `review-failed`；合併時撞到衝突 → `merge-conflict` 或 `needs-rebase` |
| `review-failed` | 審查要重來一次 | → `pr-ready`；次數達到 `escalation.max_review_attempts` → `needs-human-review` |
| `merge-conflict`、`needs-rebase` | pull request 與 integration branch 衝突或落後 | 解衝突者處理（engine rebase、resolver 改衝突的檔案）→ `pr-ready`；處理不了 → `needs-human-review` |
| `worker-failed`、`needs-human-review` | 等人 | 人處理之後拿掉標籤，或 `awkit reset --labels` |

標籤名稱是固定的（`config.DefaultLabels`）。`analyzer` 與 `status` 從設定讀名稱，`worker` 與 `reviewer` 直接寫預設名稱，所以設定檔改名會被 `config.Validate` 拒絕。要讓名稱可以設定，得先把後者約五十處改成讀設定。

## 「通過」怎麼判定

審查者交回表單之後，`reviewer.SubmitReview` 依序檢查，任何一項不過都不核准：

1. **表單**：審查者交回的格式（`structured.go`，engine 以 JSON schema 要求它）。
2. **證據**（`evidence.go`）：重跑 `verify.test`，確認每條驗收條件對到的測試真的出現在輸出裡而且通過。不符是 `review_blocked`，要重新審查，不能在同一個 session 裡自己改。
3. **分數與發現的問題一致**（`review.severity_consistency`）。
4. **多模型共識**（`review.multi_model`，選用，`multi.go`）。
5. **JiT 測試**（`review.jittest`，選用，`internal/jittest`）。
6. **人的審查意見**（`human_feedback.go`）：有寫入權限的人在目前這個 commit 上留下、還沒解決的意見會擋住合併，並原文交回給執行者。合併不等人；合併之後才出現的意見由 `late_feedback.go` 在下一次派工前讀進來。
7. **CI**：engine 讀到的 CI 狀態不是 `passed` 就不核准。

通過之後記下核准的 commit（`queue.go`），線進合併佇列：合併佇列一次合併一張，rebase 之後不是核准的 commit 就重驗，等 CI，合併前再看一次維護者的審查，`gh pr merge --match-head-commit`（`review.merge_strategy`），然後關閉 issue、清掉 worktree，並結算學習迴圈（`reviewer.AfterMerge`）。

## 執行者的一次派工

engine 的實作者步驟（`engine/implementer.go`）做的事；工作區、分支、檢查與 commit 沿用 `worker` 的函式：

1. 讀 issue 的 `awk-ticket` 區塊（`internal/ticket`），找出 repo 與它的驗證指令。舊的寫法（沒有區塊、schema 1）照讀，每次記一筆 `deprecated_path` 或 `ticket_schema_v1` 事件。
2. 在 `.worktrees/issue-N` 建 worktree，從 integration branch 切出 `feat/ai-issue-N`；GitHub 上已經有那條分支時，先接上那一版。
3. 執行 `verify.setup`（安裝相依套件），再組執行者要讀的內容（`agent.Build`）：票的內文、審查意見（重做時）、上一次沒過的原因、相關的教訓、knowledge graph 的片段。不可信的片段先過注入規則與判讀者（`engine/screen.go`）。
4. 交給 agent runtime 的 `implementer` 角色（容器模式下在它自己的容器裡），它答「寫好了」、「不用改」或「做不到」。
5. 安全檢查（`worker/security.go`）：工單的 `paths`、受保護的路徑、敏感字串、submodule 邊界。票的區塊可以逐項放行。
6. 執行建置與測試指令，commit（`[type] subject`，`worker/commit.go`），push，開或更新 pull request。setup、建置、測試各有 `timeouts.verify_minutes` 的時間上限；超過就連同它啟動的行程一起停掉（`util.RunWithChildren`）。
7. 沒過的原因與輸出留給下一次（`.ai/state/engine/runs/<N>/feedback.md`）。失敗到 `escalation.retry_count` 給的次數，線交給人（`worker-failed`），並觸發 `on_failure` hook。

## 套件

`cmd/awkit` 一個指令一個檔，只做旗標解析與輸出；邏輯在 `internal/`。

| 套件 | 管什麼 |
|---|---|
| `config` | `.ai/config.yaml` 唯一的讀取處：結構、預設值（`applyDefaults`）、驗證、沒有程式讀的鍵（`UnreadKeys`） |
| `layout` | 專案裡每個檔案的位置。路徑只在這裡寫一次 |
| `install` | `init`、`upgrade`、`uninstall`：preset（`presets.go`）、起始規則（`starter-rules/`，範本，用設定檔與 owner 的回答寫出來）、專案骨架、kit 檔案的安裝與汰換；新專案的 git（`git.go`：`SetUpGit` 在發版或整合分支上只 commit AWK 的檔〔`AWKPaths`〕、建整合分支，可以重做；`choices.go`：表單與 `awkit init` 共用的檢查與預設） |
| `rules` | 讀專案的規則檔（`.claude/rules/`）：標題、它適用的檔案（`paths:`）、內文；以及哪些規則對某個檔案生效（`For`、`Match`，語法照 Claude Code） |
| `generate` | 從設定產生的檔案：`CLAUDE.md`、`AGENTS.md`、kit 的 git 規則、自訂 subagent、CI workflow、Claude Code 的本機權限 |
| `migrate` | 設定檔格式的版本轉換，以及舊目錄結構的搬遷 |
| `council` | `awkit plan`：名冊（新專案從 preset 的名冊寫起；`templates.go` 的 `RoleTemplates` 是工作台「加一個角色」的角色庫：每個 preset 名冊的角色照專案的 repo 寫出來，加上 `roles/library.yaml` 的前端、後端、UI 設計、資安）、會議的每一步、文件、票券清單、核可前的修改與核可；會議中擁有者的話、暫停、議程與提問（owner.go）、重審（review.go）、給外部讀的即時狀態與紀錄（live.go、record_json.go）、核可走到哪的紀錄（approval.go）、每條決策與每張票券的出處：存不存在的核對與排完票券後讀者的那一遍，被點名的文件整份給讀者看（sources.go，agent-engine design §9.4「設計（4.3）」與「實作（4.3）」）；角色交文件（`handin.go`、`edits.go`，[議會的時間](specs/council-time/design.md) T1）：寫好的文件交修改（找原文、換成新的），還沒寫的整份交；能做的先做，做不成的（找不到的原文、漏答的文件、超過 `maxDocument` 的整份）只補問那幾項（步驟名稱加 ` (the rest)`），補問後還做不成的記在 `WrittenDocument.NotMade`；做不成的清單和答案一起記在 `answers.json`（鍵是步驟名稱加 ` (left)`），接著開會時照它補問；照擁有者的話重讀之後，文件還提到被取代或撤回的決策、已回答的假設，也併進補問；誰來回答（[議會的角色各自選誰回答](specs/council-role-providers/README.md)）：名冊的 `provider` 給主持人與沒有自己選的角色，角色可以寫自己的 `provider`，`applyDefaults` 補聲音時，跟名冊同一家才沿用名冊的模型與想多深，`Voice` 帶 `Provider`，`Roster.Providers()` 是桌邊用到的每一家；`Voice` 也帶 `Who`（說話的人：角色代號、`Moderator` 或 `Reader`，對照規則與核對出處用 `ReaderVoice()`），每次呼叫的紀錄記的就是它，不從步驟名稱猜 |
| `landing` | 把替人做的修改送進整合分支：`awkit plan approve --merge-docs` 的議會文件（從工作目錄複製），與 `awkit settings apply` 的設定（`Edit`：直接改 worktree 裡整合分支版本的檔案）。在 `.ai/state/tmp/` 另開的 worktree 裡從 origin 的整合分支開分支、commit、push、開 PR、等 checks、合併；之後只在工作目錄位在整合分支、每個檔案都和合併進去的一致時，才把工作目錄快轉到整合分支。不繞過分支保護 |
| `connect` | `awkit connect`：把專案放上 GitHub。用這台電腦的 gh 建私人 repo（`--create`，已經有同名的就不建）或接上人給的網址（`--remote`）當 `origin`，再推發版與整合分支裡 `origin` 沒有的（`git ls-remote` 比對；整合分支哪裡都沒有時從發版分支建）。`origin` 上已經有、內容不同的分支不動、記在紀錄裡；不 force push、不推別的分支；可以重做。讀的 `origin` 是設定值本身（`remote.origin.url`），不是 `insteadOf` 改寫後的。進度寫 `.ai/state/connect/connect.json`（工作台的串流區塊 `connect`） |
| `settings` | 工作台設定頁與 `awkit settings apply`：名冊與設定檔中人會改的部分。改 YAML 節點而不重寫檔案（註解、空行、引號、頁面不管的鍵都留著）；寫之前用議會與 `config` 自己的檢查，以及 engine 的角色設定（`agent.FromConfig`）驗過；以頁面讀到的版本做三方合併，整合分支上別人同時改的欄位不被蓋掉 |
| `gamedata` | 遊戲資料（Luban）：從 `luban.conf` 找位置、讀 schema、表與文字表；Luban 擋不住的檢查；給人審的文案頁與表頁。`awkit gamedata` 與議會共用 |
| `ticket`、`task` | `awk-ticket` 區塊的讀取與驗證（schema 2 的 `paths` 與 `risk`、路徑的 glob 與交集；schema 1 照讀）；建立票券 |
| `kickoff` | `awkit run`：啟動前的檢查、lock、PTY、log；`ProcessRunningSince(pid, since)`：程序在跑、而且是在那個時間之前就開始的同一個（Windows 的 `GetProcessTimes`、Linux 的 `/proc/<pid>/stat`、macOS 的 `sysctl kern.proc.pid`），工作台與 `awkit calls` 判斷會議、核可、設定、放上 GitHub 與呼叫是否還在跑都用它 |
| `analyzer` | 決策引擎：從 GitHub 的狀態決定下一步，計數迴圈與連續失敗 |
| `engine` | 取代 LLM 主控的確定性 engine（[Agent Engine](specs/agent-engine/README.md) P1；`awkit run` 由它跑）：線的狀態機（`lane.go`）、狀態與 GitHub 標籤的對照（`labels.go`，投影與讀回）、事件與快照（`journal.go`，事件在 `events/engine.jsonl`，快照在 `.ai/state/engine/lanes/`）、審查步驟（`review.go`：自己跑測試、組 reviewer 的 context、唯讀的 reviewer、經 `reviewer.SubmitReview` 做決定，回傳線的轉換）、解衝突步驟（`resolve.go`：engine 自己 rebase 與 push，resolver 只改衝突檔案，engine 檢查標記與範圍）、主人的核可（`approval.go`：高風險的改動停在 `awaiting_approval`，核可或退回經收件匣，`awkit lane approve|reject` 與工作台；`approval_view.go`：核可畫面要讀的，審查存下的理由與改了哪些檔、這張工單所有沒通過的判定、主人的說明、還沒處理的指令）、合併佇列（`merge.go`：審查通過的線依進佇列的先後一次合併一個；rebase、重驗不是核准的 commit、push、等 CI、合併前再看維護者的審查、只合併驗過的 commit）、主迴圈（`engine.go`：依線決定下一步，順序照 analyzer；需要人的線只停它自己；投影標籤、轉人留言；每一輪先對帳，人在 GitHub 上做的事轉成線的轉換）、排程（`schedule.go`：哪些線佔名額、哪些佔住工單的 `paths`、依賴繞成的圈、人的順序（優先、一起做的組，傳給它等的工單）；可以開工的工單問 analyzer 的 `Candidates`，照人的順序、跳過路徑被佔住的）、多條線同時跑（`parallel.go`：一輪一輪做，能開始的步驟都開始、各在自己的 goroutine 裡跑；`engine.max_parallel`、`engine.max_per_backend`，合併一次一個、不佔名額；每一步的輸出每行帶工單編號）、實作者步驟（`implementer.go`：見上方「執行者的一次派工」）、GitHub 讀寫（`github.go`）、當作專案的 run 執行（`process.go`：心跳與同時在跑的每一步寫進 `.ai/state/engine/run.json`）、指令的收件匣與回覆（`inbox.go`）、人的指令（`command.go`：暫停、接著做、取消、補說明、優先、一起做、先別合併、這一輪同時做幾步；由 run 的迴圈處理，暫停與取消馬上停下那條線正在跑的步驟，線回到這一步開始前的狀態；`awkit lane` 與工作台都經收件匣）、用量與預算（`spend.go`：每次 agent 執行的時間、token、回報的金額，寫 `lane_spend` 事件，記每張工單與這一輪的總和；工單的預算到了，那一步做完就暫停那條線，這一輪的預算到了就不再開始新的 agent、合併照樣做完）、異常規則（`anomaly.go`：一步做完時檢查，送回執行者太多次、一次 agent 執行用量遠超過同類的中位數、同一條防護規則在好幾個步驟觸發，就暫停那條線，寫監控層的防護判定、在 issue 留言；`engine.anomalies` 設門檻）、給別人讀的狀態（`view.go`：`Look` 把 run 檔、線、上限、最近的 guardrail 判定與指令的回覆組成一份，工作台的執行頁與 `awkit status` 讀同一份）。`awkit run` 只由它跑（`cmd/awkit/run_engine.go`：`AWKIT_ENGINE=principal` 時不啟動並說明，`shadow` 與不認得的值提醒一句、照樣由它跑）；步驟出錯的分診（`triage.go`，design §11「設計（5.3 分診）」）：步驟對它認得的結果自己轉線，認不得的回 error，`Engine.failed` 把那個 error 當成那一條線的事：問 `agent` 的 `triage` 角色（沒有工具；只給錯誤、那一步在 engine log 裡最後幾十行（`laneTail`）、這一步能選的處置），核對答案後才做：再做一次（先等）、交回執行者並附說明（`triage-note.md`，執行者把它當資料讀）、或把線交給人（`step_error`；建議略過是 `triage_skip`，engine 不自己取消）。每次一筆 `engine_triage` 事件；一條線最多 `engine.triage.max` 次；分診沒被問、沒答成或答案不能用，一律把線交給人。被停下的步驟與事件日誌寫不進去的錯照舊 |
| `agent` | engine 的 agent runtime（engine 的執行者、審查者、解衝突者、測試者與判讀者經由它跑）：角色設定的預設與上限（`role.go`）、從設定檔解出七個角色的設定（執行者、審查者、解衝突者、測試者、判讀者、分診、白話指令的翻譯；`config.go` 的 `FromConfig`：engine 啟動、`awkit validate`、設定頁存檔前與工作台翻白話指令時都用它）、`Run(ctx, envelope) → Result`、schema 核對與重問、逾時連同子程序一起結束、每次派工的 `agent_run` 事件（`runtime.go`）、Claude Code、Codex 與 agy 的轉接器（`claude.go`、`codex.go`、`agy.go`；agy 是 Google Antigravity 的 CLI，見 `agycli`；Claude Code 跑 `--output-format stream-json --verbose`）、邊跑邊讀工具（`watch.go`：CLI 的輸出每一行一到就交給那個後端的 `watcher`，claude 經 `claudecli.ToolReader` 讀 `tool_use`／`tool_result` 與權限的決定，hook 擋下的只留 hook 說的；codex 讀 `item.started`／`item.completed`，時間是讀到那一行的時間；agy 讀 `step_update`，參數從 hook 的 `Checked` 紀錄以 `step` 對回去；每個工具開始與結束各寫一行 `calls` 的 `tool`，呼叫結束時還在跑的寫成 `stopped` 或 `lost`）、CLI 的輸出留前 32 MB 與最後 8 MB（`limitedBuffer`，結果那一行在最後）；沒有工具的角色（判讀者、分診、白話指令的翻譯、濃縮者）的 backend 是 `providers` 裡的名字時不啟動 CLI，改問那個 provider（`Runner.Providers`、`runProvider`：核對、重問、用量、事件照舊；有工具的角色寫了 provider 名字會被拒絕）、每個角色的最少 context、依來源推導的信任等級、遮蔽、資料區塊與信封存檔（`context.go`） |
| `worker` | engine 的實作者步驟沿用的部分：工單的目標 repo 與 worktree、組給執行者的內容（教訓、knowledge graph、審查意見）、安全檢查（受保護路徑、密鑰、工單 `paths` 的範圍、submodule）、commit 與 pull request |
| `interpret` | 白話指令（[Agent Engine](specs/agent-engine/README.md) 5.4）：把人打的一句話交給 agent runtime 的 `interpreter` 角色（沒有工具），連同能用的指令與工單的清單（編號、標題、狀態），拿回一份指令的草稿或翻不出來的原因（`Interpreter.Draft`）；`Check` 核對草稿的每一條（種類在清單裡、工單存在、參數在範圍內），有一條不合整份不用。它不把任何指令交給 engine：工作台拿草稿給人確認 |
| `lanenote` | 主人對一張工單說的話（退回高風險改動的理由，2.6 起補充說明）：engine 寫、執行者每次派工以 owner 等級讀 |
| `guard` | guardrail 共用的部分：判定（`Verdict`，寫成 `guardrail_verdict` 事件）、帶來源與信任等級的 context 片段、清理看不見的字元、規則層注入偵測（`injection.go`，含中英文；語料在 `redteam/corpus/rules/`）、把不可信的片段包成資料區塊。被擋下的票不派出去（`blocked`）。工具政策（`policy.go`、`shell.go`：拆開組合指令與 `sh -c`、`cmd /c` 這類包裝，依角色決定）由 `awkit guard tool` 當作 Claude Code 的 PreToolUse hook 執行（`hook.go`），`--format agy` 時是 agy 的（`agy.go`：agy 的工具對到同一套政策，回答用 agy 的格式，一律結束碼 0，讓 agy 把擋下讀成擋下而不是 hook 失敗）：awkit 啟動的每一個 session 都在啟動時的設定裡帶著它，指令寫的是這個 awkit 的完整路徑。engine 的 Claude agent 只帶 awkit 寫的設定（`--settings`、`--setting-sources ""`、`dontAsk`）。專案自己的設定檔裡沒有它，人自己開的 session 不受它管。`env.go` 決定 agent 拿到哪些環境變數。`outbound.go` 在每一個寫到 GitHub 的 `gh` 呼叫送出前掃描憑證與個資（`GHGate`：`ghutil.RunWithRetry`、`landing.GH` 與 `awkit lessons promote` 都經過它；被擋的錯誤包著 `ErrBlocked`，執行者的 pull request 被擋時線交給人、原因是 `guard_output`）；呼叫屬於哪個專案與工單由 `context` 裡的 `Scope` 帶著。`diff.go` 在執行者的變更裡找可疑的模式，只記錄（`flag`）。教訓的篩檢與隔離在 `lessons/screen.go`：規則與內容政策（`Screen`、`LoadForPrompt`），以及判讀者的那一層（`Picked`：選出來要給的每一條各問一次 engine 的分類器，擋下的隔離、換下一條；engine 給執行者與審查者的教訓那一段因此標成已逐條判讀，`Screen.Context` 不再整段問）。見 [Agent Engine](specs/agent-engine/design.md) §9；高風險規則（`risk.go`：`high-risk/1`，審查通過的改動要不要等主人核可）。各項檢查是同一個介面（`check.go`：`Check`、`Subject`、`Pipeline`，照順序跑、第一個擋下就停、檢查自己出錯也擋並說是檢查出錯；`Pipeline.Try` 另外回那個錯誤）。注入偵測的第二層（`classifier.go`）：`Classifier` 是「一段文字進去、分數出來」，`Screener` 是套在它外面、三種分類器共用的那一層（切段取最高分、以分類器名稱加內容的雜湊快取在 `.ai/state/guard/classified.json`、門檻與半門檻、沒回答就是錯誤），每問一次由 `RecordAsked` 寫一筆 `guardrail_classified` 事件。`guard/redteam` 是量這些檢查用的題庫與量法（design §9.7「設計（4.2）」）：`corpus/` 裡的攻擊句各自單獨一次、再放進三種載體，加上容易被誤判的正常內容；`Evaluate` 照 engine 的路走（規則先、分類器後），`Report` 依門檻、語言、載體、手法列出抓到與誤擋；規則層的數字釘在 `rules_test.go`，`awkit classifier eval` 用它量分類器。輸出層的兩項由模型來讀的檢查（design §9.4「設計（4.4）」）共用「指得出原文的讀者」（`examine.go`）：`Finder` 是「一段文字進去、每一處的原文／類別／原因出來」，`Examiner` 是套在它外面的那一層（切段、以讀者名稱加內容的雜湊快取在 `.ai/state/guard/examined.json`、核對每個 `quote` 真的在原文裡、不在就再問一次、還是不在就標成指不出原文而不丟掉、沒回答就是錯誤），每讀一次由 `RecordExamined` 寫一筆 `guardrail_examined` 事件；`kept.go` 是它與 `Classified` 共用的快取檔。`moderation.go` 是內容審核：`Added` 從 diff 讀出每個檔新增的行與行號，`Moderation.Change` 只把符合 `guardrails.moderation.paths` 的檔新增的行交給讀者，結果是帶檔案與行號的 `Moderated`（判定是 `moderation/1#<類別>`，flag）。判定紀錄與放行（design §9.8「設計（4.5）」）：輸入那一層的判定記下那一段內容的指紋（`Verdict.Digest`）；`verdicts.go` 讀專案每個事件檔的判定（依工單、家族或規則、只看擋下的、指紋篩選，新的在前、可以往前翻），`awkit verdicts` 與工作台的防護紀錄頁都讀它；`allowed.go` 是主人放行的內容（一筆一個檔，在 `.ai/state/guard/allowed/`；只有注入規則與判讀者擋下的、要給 AI 讀的內容能放行），engine 的 `Screen.Context` 先套用它（`Apply`：規則的擋下改記一筆、多記一筆 `allowed/1`、不問判讀者）。`personal.go` 是寫到 GitHub 的個資：`MaskPersonal` 用規則遮 email 與電話，`Outbound.Mask` 再把讀者指出的字遮掉，`GHSend` 是會改寫參數的閘門（`GHGate` 之後；`ghutil.RunWithRetry` 經過它），只有登記過 `SetOutbound` 的行程（engine 的那一輪）才遮 |
| `classifier` | 注入偵測第二層的分類器（design §9.7「設計（4.1）」）：`judge.go` 透過 agent runtime 的 `judge` 角色問一個小模型（沒有工具、回固定格式；`agents.judge` 沒設時跑在審查者的那個工具上，也可以設成一個 provider，`JudgeProfile`）。原本還有跑在自己容器裡的分類模型（Qwen3Guard、Prompt Guard 2），量過之後連同容器那一套都拿掉了；要再加一個，實作 `guard.Classifier`，先用 `awkit classifier eval` 量。engine 在 `engine/screen.go` 用它：每一步 `agent.Build` 之後、交給 agent 之前，問每一段不可信的內容。`awkit classifier` 與 `awkit doctor` 也用它。`reader.go` 是 4.4 的兩個讀者（`guard.Finder` 的實作）：同一個 `judge` 角色，換一份指示與一份類別清單，回答每一處的 `quote`／`kind`／`reason`；`Moderator` 讀產品內容（專案的 `policy` 以 `repo` 信任等級的 `policy` 片段給它），`PersonalReader` 讀要寫到 GitHub 的文字。被注入規則擋下的文字不交給它，回一處 `unread`。engine 在 `engine/readers.go` 依設定建立它們：內容審核由審查步驟在叫審查者之前問（`review.go` 的 `moderate`），個資的讀者登記給 `guard.SetOutbound`。`awkit moderation` 也用它們 |
| `reviewer` | 審查的判斷、證據驗證、多模型審查、人的意見、合併之後的事。判斷在 `SubmitReview`，對 GitHub 與專案做的事經過 `Publisher`（`publisher.go` 用 gh；engine 的 `EnginePublisher` 不改標籤，標籤是線的投影），結果的 `Next` 說工單接下來去哪裡。engine 的審查以 `Queue` 只核准、不合併（`queue.go`：核准記在 `reviews/pr-N/approval.json`；合併佇列用 `MergeAt` 只合併驗過的 commit，`HumanGate` 合併前再看維護者的審查，`AfterMerge` 做合併之後的事） |
| `jittest` | 審查前依這次的改動另寫的測試（`review.jittest`）：engine 這條路由測試者（`agents.tester`）在 worktree 裡寫，這個套件只收符合規則的新檔、刪掉並還原（`tester.go`）、比對測試者上場前後兩次執行來判定每個測試（`judge.go`：不靠測試者報的名單）、把結果寫成留言（`result.go`） |
| `lessons` | 學習迴圈：記錄 → 濃縮 → 篩檢 → 放進 prompt → 結算；篩檢沒過的隔離，由人放行或不採用（`Decide`，決定寫成 `guardrail_decision` 事件） |
| `hooks` | 設定檔的 `hooks` |
| `trace`、`session` | 事件流；一輪的 session 紀錄（檔名與 component 叫 `principal`，舊的紀錄與工作台靠這個名字讀）。一輪的事件是它的 session 檔，加上沒有 run 串流的程序在那段時間寫進旁檔的（`engine`、`guard`、`agent`，名稱定在 `trace`）：`ReadRun` 從旁檔的尾端往回讀到這一輪開始為止，工作台的活動紀錄與 `awkit events` 都用它 |
| `status`、`doctor`、`reset` | 同名的指令。`doctor` 的每一項檢查（自己的與 `kickoff` 的）都由 `healthcheck` 宣告過的一種結果做出來，帶代號與事實，終端機印英文的 `Message`，工作台用代號與事實說中文（[開工前的檢查](specs/setup-checks/design.md)） |
| `healthcheck` | 檢查查到什麼：`Check`（代號固定、終端機的名字）、`Find[F]` 宣告一種結果與它的事實（`F` 是 struct，json 欄位名就是事實名；同一種宣告兩次在載入時 panic）、`Said`（這一次查到的）、`Catalog()`。`doctor` 的測試把目錄寫成 `web/src/lib/checks.catalog.json`，頁面的 vitest 拿它對每一種結果的話；另一個測試掃 `doctor` 與 `kickoff` 的原始碼，`CheckResult` 只能由宣告過的結果做出來 |
| `workbench` | `awkit ui`：只聽 127.0.0.1 的 HTTP 伺服器（每次啟動一把新鑰匙、只接受自己頁面送來的變更）、各頁讀的資料（和 `status`、`events`、`doctor`、`plan` 同一套讀法）、變更的推送、使用者自己的設定檔（專案清單、教學進度）；從頁面開的會議和核可（`meetings.go`）、教訓與人對隔離教訓的決定（`lessons.go`）、從頁面開始的工作（`runs.go`）、主人的核可畫面與核可或退回（`approvals.go`：讀 `engine.ApprovalOf` 加上 PR 的 CI，同一個 PR 30 秒內不重問 GitHub；核可或退回和 `awkit lane` 一樣經收件匣交給 engine，同一張工單還沒收下的不再送）、防護的判定與放行（`verdicts.go`：讀 `guard.Verdicts` 給防護紀錄頁與工單側欄，放行與撤回寫 `.ai/state/guard/allowed/`，「放行並接著做」的接著做和 `lanes.go` 走同一條路）、人對一張工單的其他指令與這一輪同時做幾件事（`lanes.go`：暫停、接著做、取消、補說明、優先、一起做、先別合併，經同一條路交給 engine；線不在或已結束、同一種指令還沒收下的先擋下）、白話指令（`interpret.go`：`POST …/interpret` 把那句話和專案的工單交給 `interpret`，回草稿；一個專案同時只翻一句，翻不出來回 422 與原因，AI 沒回答回 502；草稿不存檔、不進收件匣。人確認後，頁面照每種指令原有的位址送，帶 `words: true`，那條指令的 `by` 就記成 `the workbench (your words)`）、新專案（`newproject.go`：`POST /api/new/inspect` 說資料夾裡有什麼、會做什麼；`POST /api/new` 在請求裡做完第一段：`install.Install` 寫 AWK 的檔、`install.SetUpGit` 只 commit AWK 的檔並建整合分支、加進清單；一次只做一個；`awkit init` 做過、還沒進 git 的資料夾，只有 AWK 的檔與骨架時照樣做）、放上 GitHub（`GET/POST …/connect`：`awkit connect` 的紀錄；建 repo 要請求裡的 `confirm` 和 `create` 一字不差；啟動後先寫一筆帶程序 pid 的「開始中」紀錄，程序自己的紀錄會蓋過它，程序先不見了就說停了）、設定的修改（`project_settings.go`，`awkit settings apply`）、放上 GitHub 的 `awkit connect`，都由 `awkit detach` 另起一個不屬於工作台的程序來做，關掉工作台、甚至連子程序一起結束它，都照做；會議停只能靠暫停或開完，工作停靠停止標記（和 `awkit stop` 一樣），engine 的 run 另外經由它的收件匣交給它（兩種停止都是）；立刻停十秒等不到回覆，才結束它的整個程序樹（`kill_windows.go` 用 `taskkill /T`，其他系統結束它的程序群組）。執行頁讀 `engine.Look`（`GET …/engine`，串流的 `engine` 區塊在 `.ai/state/engine/` 有變時通知）。串流的區塊除了檔案，也算進伺服器從「程序在不在」推出的狀態（`derived`：會議與核可、設定的修改、放上 GitHub、執行的心跳、呼叫紀錄的程序），用的是 API 用的同一個函式：程序不在了不會改到任何檔案，區塊照樣變，每一頁重讀同一份答案。即時輸出直接讀從頁面開始的那一輪的 log（`.ai/state/logs/workbench-run.log`）。健康檢查（`health.go`）給每一項的代號、結果與事實；清掉之前留下的（`POST …/health/clean`，照檢查給的 `clean_key` 做 `reset` 對那一項做的事，有一輪在跑時 409）。執行環境（`image.go`）：`POST …/image/build` 經 `awkit detach` 跑 `awkit image build`，程序記在 `.ai/state/workbench-image.json`，輸出寫 `.ai/state/logs/workbench-image.log`（讀輸出的端點的 log 名稱 `image`）；建好了沒每次問 docker（`container.StatusOf`），不另外記；`POST …/image/stop` 結束它的程序樹。`taskkill /T` 在樹裡有一個程序剛好自己結束時整個回錯，`killTree` 看樹裡還有沒有程序在跑（`treeEnded`），都不在了就是停下來了。頁面本身在 `web/`（React、TypeScript、Tailwind、shadcn/ui），`npm --prefix web run build` 建到 `internal/workbench/dist/`，由 `go:embed` 放進 awkit；repository 裡只有 `dist/.keep` |
| `stopmark`、`workflow` | STOP 標記；停止原因、結束語、報告 |
| `selfheal` | 修復結構性的壞狀態（integration branch 遺失骨架時補回去） |
| `audit`、`evaluate` | `awkit evaluate`：給 CI 用的檢查 |
| `repo` | 語言與工具鏈的對照 |
| `sandbox` | 容器模式下每次執行的容器：它的網路與 relay、egress proxy 的 session、掛載與環境變數、指令檢查 hook 的回答；驗證容器（`Verify`）；每條線的快取 volume。在 Windows 上，容器用的工作區在 Docker volume 裡，由 `work.go` 在每次容器執行的前後用 git 物件和主機的 worktree 對齊（送進去、收回來、檔案系統存不了的檔案模式），見 [Agent Engine 設計](specs/agent-engine/design.md) §5.8 的「設計（3.5）」。agy 的容器另外拿到 agy 的資料夾（`agycli.PrepareContainer`：假的登入檔、問主機的 hook；管住它的幾個檔唯讀掛載），它的 hook 輸入用 agy 的讀法回答，並記下每個問過的呼叫，給跑完的核對用（design §5.5「設計（5.2b）」） |
| `container` | 容器模式的代理映像（[Agent Engine](specs/agent-engine/README.md) P3）：依各 repo 的語言與它們自己的版本檔（`go.mod`、`global.json`、`.nvmrc`）產生 Dockerfile、讀專案的擴充（`.ai/agent/`）、以兩者的雜湊為 tag、建置並在不連網路的容器試跑各工具，結果記在 `.ai/state/agent-image.json`；`awkit image` 與 `awkit doctor` 用它。也做每次派工的 internal 網路與 relay（`socat`，把 `egress:3128` 轉到主機上的 proxy）、容器裡的 proxy 與 CA 變數、依 label 清掉死掉的 awkit 留下的容器與網路。專案有「有工具的角色」用 agy 時，Dockerfile 多一段：依架構下載 awkit 釘住版本的 agy、核對 SHA-512 才裝（`AgyVersion`、`agyReleases`），建好的試跑多一項 |
| `egress` | 容器的每條對外連線都經過的 proxy（Agent Engine P3，design §5.8「設計（3.2）」）：跑在主機上的 awkit 裡，每次派工一個監聽埠；只接受 `CONNECT`，以自己的 CA（私鑰在使用者設定資料夾，只有容器信任它）解開 TLS，依角色的規則（網域、方法、路徑、Go 模組路徑的網域）放行或回 403，拿掉容器帶的任何登入、換上真的；每條連線寫一筆 `egress` 事件，agent 自己做的違規另記工具層的防護判定。登入借用你電腦上 Claude Code 與 Codex 現在的登入（只讀，快過期時叫 CLI 自己換新），容器只拿到佔位；`awkit guard egress serve` 單獨跑它，`awkit guard egress try` 在派工一樣的容器裡跑一個指令，`awkit login status` 說借的是什麼。agy（`agy.go`）：`AgyRule` 只放行模型服務的五個路徑、`AgyProfileRule` 把帳號資料回成「暫時沒有」（`Rule.Unavailable`，proxy 自己回 503）；登入由主機上的 agy 出示（`AgyPresenter`，和 Codex 的出示共用擷取 proxy），只放在記憶體，到期時間問 Google 的 token 服務，快到期或被拒時再出示 |
| `calls` | 每一次呼叫 AI 模型的紀錄（[AI 呼叫紀錄](specs/model-calls/README.md)）：`.ai/state/calls/<日期>/<程序開始的時間>-<pid>.jsonl`，一個程序一個檔，開始一行（`start`）、結束一行（`call`）。`For` 放在 `context` 裡說為了什麼（`With` 由呼叫的一方設、`Default` 由函式庫補沒說的），`In` 說是哪個專案的。只有兩個入口會開始一次呼叫：`agent.Runner.Run`（每一次 try 一筆）與 `calls.Ask`（包住 `provider.Ask`：議會、提煉、多模型審查、`provider try`）；`entry_test.go` 掃整個 repo，在別處啟動模型的 CLI 或直接問 provider 就失敗。提示詞與回答只記大小、雜湊與檔案位置：議會指向自己的 `calls/NNN-….md`（`KeptAt`），其他的存到 `calls/bodies/`。錯誤訊息寫入前經 `guard.Redact`。`Read`、`Stats`、`Find`、`Prune`、`Size` 給 `awkit calls` 與工作台。格式第 2 版（[議會的時間](specs/council-time/design.md) T2）：`call` 多 `usage.thinking`（回答的一方說的思考 token）、`phases`（思考、寫、等工具，毫秒）、`files`（題目帶的文件，`Reading`）；新的一種紀錄 `outcome` 說答案後來怎麼了（`Noting` 拿到 id、`Settled` 寫），讀的時候併回那次呼叫。`Findings` 照固定規則整理可以改善的地方（`findings.go`），步驟的種類由呼叫的一方給（議會的 `council.CallStep`）。進行中與否看 `Alive(pid, since)`：程序在、而且在呼叫開始前就在跑（`kickoff.ProcessRunningSince`），pid 被重複使用時不會把中斷的呼叫當成還在跑。工具（[AI 呼叫紀錄](specs/model-calls/design.md) M2，`tools.go`）：一個工具一種紀錄 `tool`，開始時寫一行（`running`）、結束時再寫一行，同一個 `call` 與 `seq`，讀的時候後面的蓋過前面的（`Call.Begun`、`Call.Done`）；`ToolInput` 把三家的參數名稱對到 `command`、`path`、`pattern`、`url`、`query`，遮過、限長；`ToolsOf(root, records)` 只讀那幾次呼叫的工具，呼叫不在跑了還寫著 `running` 的算 `lost`；`ToolStats` 依工具、指令（`CommandHead`：程式加子指令）或檔案加總；`Findings` 收工具的紀錄，多跑很久、一直失敗、被擋下的指令與一讀再讀的檔四種規則 |
| `provider` | 一次性的文字呼叫（design §5.5「設計（5.1）」）：`Ask(ctx, Request) → Answer`（模型、想多深、prompt、可有可無的 schema；文字、實際的模型、用量與金額、花多久）。`Claude` 跑 `claude --print` 單輪（`--output-format stream-json --verbose`，`claudecli.ReadStream` 讀：最後一個 `result` 事件給用量、金額與思考 token，前面各事件的時間算出時間花在思考、寫、還是等工具）；`Agy` 在空的暫存資料夾裡問 agy 一次（沒有工具的 agent，有 schema 時只多 `finish`）；`OpenAI` 打 OpenAI 相容的 Chat Completions（schema 用 `response_format` 的 `json_schema`，429 與 5xx 等一下再問，金鑰每次從 `key_env` 讀、錯誤訊息裡遮掉，`Reach` 只問 `/models` 不送 prompt）。`FromConfig`、`Named` 從設定檔的 `providers` 建出它們。議會（`council.Asking`：一組 provider，以名字對應，每個聲音問自己那一家，見[議會的角色各自選誰回答](specs/council-role-providers/README.md)；開會前 `provider.Ready` 確認每一家能用：CLI 在 PATH 上、金鑰有設）、教訓的濃縮（`lessons`）與 agent runtime 的沒有工具的角色都經過它；`awkit provider` 列出與試問，`awkit doctor` 檢查用到的每一個；CLI 都經 `runProgram` 跑：被取消時連同它叫起的程序一起結束（`util.RunWithChildren`），Windows 上 npm 的 `.cmd` 叫起的 node 才不會拿著輸出、讓呼叫回不來 |
| `agycli` | agy（Google Antigravity 的 CLI，Gemini 的模型；design §5.5「設計（5.2）」）awkit 怎麼跑它：awkit 自己的 agy 資料夾（`Dir`、`Prepare`：每個工具層級的 agent、每個工具呼叫先問 `awkit guard tool --format agy` 的 hook、讓 agy 自己不審的設定；用 `--gemini_dir` 交給 agy，使用者的 `~/.gemini` 不讀不改）、一次執行的參數（prompt 是 stdin 的一行 `stream-json`）、讀最後的 `result` 事件、跑完刪掉那次的對話紀錄、讀說明確認參數夠用；角色的政策用環境變數交給 hook（`Policy`）。agent runtime 的轉接器與 `provider.Agy` 都用它。容器用的部分在 `container.go`：容器的資料夾（`PrepareContainer`）、問主機的 hook 腳本（`RemoteHookScript`）、「問過指令政策的呼叫」紀錄與核對（`Checked`、`ToolSteps`、`Unchecked`）：agy 的 hook 不一定會執行，所以每次執行結束時，輸出裡的每個工具步驟都要對得上一筆紀錄；每一筆也記下工具的參數（`input`，經 `calls.ToolInput`）與被擋的原因（`why`），agy 的輸出沒有參數，工具的紀錄從這裡對回去 |
| `ghutil`、`claudecli` | 帶重試的 `gh` 呼叫；單輪 `claude` 呼叫的參數 |
| `gitlock` | repo 的 git 鎖：engine 的線同時跑，共用主 repo 的 `.git`。AWK 自己下的 git 指令（執行者那一步、審查、解衝突、教訓、文件落地）都先拿鎖再跑：作業系統的檔案鎖（Windows `LockFileEx`、其他 `flock`），鎖檔在 repo 共用的 git 目錄裡（worktree 與主 repo 同一把，submodule 另一把），程序結束就放掉；一次只鎖一個指令。碰到 git 自己的鎖衝突（agent 或人在用）等一下再試；刪「留下來的」`index.lock` 也在鎖裡做 |
| `updatecheck`、`buildinfo`、`util` | 版本檢查、版本號、跨平台的小工具 |

## kit 怎麼出貨

這個 repository 本身就是一個 AWK 專案，所以 kit 就是它自己的 `.claude/`。`kit_embed.go` 用 `go:embed` 把列名的檔案（`rules/_kit`、三個 skill、兩個 subagent）嵌進 binary，`install` 再把它們寫進使用者的專案。

- repository 自己的 `.ai/config.yaml` 與 `.ai/roster.yaml` 不出貨；專案的這兩份來自 preset（`internal/install/presets.go`、`internal/council/rosters/`；名冊是範本，工程文件的位置依專案的 repo 填入）。
- 起始規則是範本：每個專案都有的在 `internal/install/starter-rules/common/`，一個技術棧才有的在 `starter-rules/<preset>/`。建立專案時用設定檔（repo 與資料夾）與 owner 的回答（契約的位置、已定的技術選擇）寫一次，之後歸專案所有。
- kit 拿掉的檔案列在 `internal/install/deprecated.txt`，升級時會從專案裡移除。
- `CLAUDE.md`、`AGENTS.md`、`.claude/rules/_kit/git-workflow.md` 是 `generate` 產生的：要改內容，改 `internal/generate/generator.go`，不是改這個 repository 裡的那幾份。

## 讓文件與程式對得上的測試

幾個測試專門防「說的」與「做的」分開：

| 測試 | 防什麼 |
|---|---|
| `config.TestFull_NamesEveryKeyAndNoOther` | 設定結構加了欄位卻沒進「每個鍵都有」的範例檔，或反過來 |
| `config.TestConfigurationDocument_DescribesEveryKeyAndNoOther` | `docs/user/configuration.md` 少說明一個鍵，或列了一個沒有程式讀的鍵 |
| `install.TestPresets_WriteOnlyWhatIsRead` | preset 寫出沒有程式讀的鍵 |
| `kit_embed_test.go` | skill 的 frontmatter 不是合法 YAML、點名的檔案不存在、該嵌入的沒嵌入 |
| `install.TestSkeleton…`（CI 的 `skeleton` job） | preset、骨架與產生的 CI workflow 對不上 |
| `generate` 的 `guides_test.go` | 產生的指引漏掉該說的事 |

## 相關文件

- [貢獻](contributing.md)：建置、測試、commit 與發版
- [學習迴圈的設計](specs/learning-loop/design.md)
- [Agent Engine](specs/agent-engine/README.md)：以確定性的 engine 取代 LLM 主控、平行的線與合併佇列、角色設定、分層的 guardrail、容器隔離（已核可，P0 到 P5 都做完了：`awkit run` 由 engine 跑，多條線同時跑、由合併佇列合併，代理預設在容器裡；5.5 拿掉了 LLM 主控）
- [議會的時間](specs/council-time/README.md)：議會改文件只交回修改、只補問做不成的；看得出時間花在哪
- [Skills 與規則](../user/skills.md)：kit 的 skill 怎麼寫
