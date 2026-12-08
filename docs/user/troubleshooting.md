# 疑難排解

東西不動的時候，先問這兩個指令。它們會說出了什麼事，也會說怎麼處理。

```bash
awkit doctor   # run 需要的東西是否齊全；之前的 run 留下了什麼
awkit status   # run 是否在跑、engine 在做哪一步、每張票走到哪、下一步
```

---

## `awkit run` 不開始

run 開始前會做一串檢查，第一個不過就停下來並說是哪一個。`awkit doctor` 把同一串檢查一次問完。

| 檢查 | 它在說什麼 | 處理 |
|---|---|---|
| gh CLI、gh Auth | 沒裝 `gh`，或沒登入 | 安裝 [`gh`](https://cli.github.com/)；`gh auth login` |
| claude CLI | 沒裝 Claude Code | 安裝 [Claude Code](https://claude.com/claude-code) 並登入 |
| codex CLI 或 claude CLI（the implementer's backend） | `agents.implementer.backend` 指定的 CLI（`codex` 或 `claude`）找不到。run 只警告，但沒有它每張票都會失敗 | 安裝它，或在 `.ai/config.yaml` 換成另一個 backend |
| Git Remote | repository 沒有 `origin` | `git remote add origin <GitHub repository 的網址>` |
| Git Status | 工作目錄有還沒 commit 的變更 | `git add -A && git commit`，或 `git stash` |
| Lock File | 另一個 run 正在這個專案裡跑 | 等它結束，或用 `awkit stop` 請它停。當掉的 run 留下的 lock 會自動清掉；清不掉時 `awkit reset --lock` |
| Config | 設定檔無效，後面是哪個鍵、哪裡不對 | 改 `.ai/config.yaml`；`awkit validate` 會把所有問題列出來 |
| Repo Paths | 某個 repo 的 `path` 不存在 | 建立那個目錄，或修正 `repos[].path` |
| Integration Branch | `git.integration_branch` 不在 `origin` 上 | 分支在本機：`git push -u origin <分支>`。分支不存在：建立它，或把設定改成 pull request 要合併進去的分支 |
| Repo Write Access | 登入的帳號對 repository 只有讀取權限 | 換一個有寫入權限的帳號或 token 登入 `gh` |

「Stop Marker」只是告知：上一次 run 留下的 STOP 標記，下一次 run 開始時會自己清掉。

檢查都過了，卻說 `The engine could not start: the agents run in containers, which cannot start: …`：代理預設在容器裡跑，而容器起不來。冒號後面是原因：

| 原因 | 處理 |
|---|---|
| `docker does not answer` | 裝 Docker（Windows 與 macOS 是 Docker Desktop）並打開它 |
| `the agent image … is not built` | `awkit image build` |
| `git on this computer does not take the settings awkit gives it` | 你電腦上的 git 太舊，升到 2.31 以上 |
| `the project (…) is … folders below its drive` | Windows 的 Docker Desktop 掛不了太深的資料夾，把專案移到淺一點的地方 |

不想用容器：在 `.ai/config.yaml` 寫 `isolation: host`，代理改在你的電腦上跑，沒有檔案與網路的隔離。

## run 一開始就結束

| 它說 | 可能的原因 |
|---|---|
| Every ticket is done. | 沒有開著的票。票是帶 `ai-task` 標籤的 open issue：自己開的 issue 要有這個標籤與 `awk-ticket` 區塊（`awkit create-task` 會處理） |
| Every open ticket waits for an issue that is not done. | 每張票的 `depends_on` 都指向還沒完成的 issue。`awkit status` 會列出誰在等誰 |
| A ticket cannot be read. | 某張票的 `awk-ticket` 區塊有誤（例如 `paths` 在它的 repo 資料夾外，或包括工作流程自己的檔案）。流程已在那個 issue 上留言說明哪裡錯 |
| The project has no configuration. / The configuration cannot be used. | 沒有 `.ai/config.yaml`（`awkit init`），或它無效（`awkit validate`） |

## 一張票卡住了

`awkit status` 先列 engine 手上的票（`Lanes`）：每張走到哪、它的 pull request、重試或失敗了幾次（以及上限）、從什麼時候；engine 正在做的那張多一行「now」，需要你的那張多一行原因，被 guardrail 擋下或標記的多一行判定。上一輪做完的也列著，更早的只算張數。

接著把每張開著的票依階段列出來。階段是從 issue 的標籤讀的：

| 階段 | 標籤 | 意思 | 你要做的 |
|---|---|---|---|
| needs you | `needs-human-review`、`worker-failed`，或 `awk-ticket` 區塊讀不懂 | 流程放棄了這張，等人處理；其他票照做 | 見下面兩節 |
| in review | `pr-ready`、`review-failed` | pull request 等審查，或審查要重來一次 | 不用做事；run 會審它 |
| in progress | `in-progress` | 執行者正在做 | 不用做事。run 被中斷而留下這個標籤也沒關係：下一次 run 會重新派工（`AWKIT_ENGINE=principal` 時會先確認那個 Worker 的結果） |
| back to its implementer | `merge-conflict`、`needs-rebase` | pull request 與 integration branch 衝突，或落後於它 | 不用做事；run 會解衝突或把票交回給執行者 |
| ready | 只有 `ai-task` | 可以開工。被審查退回、等執行者重做的票也在這裡 | `awkit run` |
| waiting | 只有 `ai-task` | 在等 `depends_on` 的 issue | 完成那些 issue |

### 執行者每次都失敗（`worker-failed`）

同一張票的派工失敗三次之後，流程會標上 `worker-failed` 並在 issue 上留言。

```bash
gh issue view 42 --comments              # 最後一次的錯誤
awkit status --issue 42                  # 結果檔與 log 在哪裡
awkit events --issue 42 --level error    # 這張票出過的錯
```

執行者每一次拿到的內容在 `.ai/state/engine/runs/42/<編號>/envelope.json`，它的答案在同一個資料夾的 `implementer/`；上一次檢查或驗證沒過的原因與輸出在 `.ai/state/engine/runs/42/feedback.md`（交出改動之後就刪掉）。`AWKIT_ENGINE=principal` 時，Worker 的 log 在 `.ai/state/logs/issue-42.worker.log`，它拿到的 prompt 與留下的摘要在 `.ai/state/runs/issue-42/`。常見的原因：

- **建置或測試指令在乾淨的 checkout 裡跑不起來。** 執行者在 `.worktrees/` 下的新 worktree 裡工作；需要先安裝相依套件、而依語言推斷的又不對的 repo，要設 `verify.setup`。
- **建置或測試超過時間上限。** 錯誤訊息是 `timeout after 10m0s, the limit of one build, test or setup command (timeouts.verify_minutes in .ai/config.yaml)`。測試本來就要跑這麼久的話，調高 `timeouts.verify_minutes`；否則找出是哪個測試卡住。
- **票太大或太模糊。** 把它拆開，或把驗收條件寫成可以測的句子。
- **執行者改了受保護的檔案**（`.claude/`、`.ai/agent/`、`.agents/`、`.gemini/`、`.ai/config.yaml`、`.ai/roster.yaml`、`CLAUDE.md`、`AGENTS.md`、`GEMINI.md`、`.mcp.json`）。票真的需要改它們時，在 `awk-ticket` 區塊加 `allow_script_changes: true`。
- **diff 裡有看起來像密碼或金鑰的字串。** 確實需要時（例如測試用的假金鑰），在區塊加 `allow_secrets: true`。
- **改動伸到工作區外面。** 訊息是 `the change reaches out of the worktree`，後面是哪個檔：一個指到工作區外面的符號連結，或執行者自己放的 git repository（裡面有 `.git` 的資料夾）。這種改動不交出去，下一次派工會告訴執行者拿掉。專案真的需要連結時，讓它指到專案裡的檔案（用相對路徑）。
- **Windows、容器模式：容器寫的東西收不回來。** 訊息以 `what was written in the container was not brought back to the worktree` 開頭，後面是原因，這一次的改動整個不收，下一次派工會把原因交給執行者：
  - `cannot be a file on Windows`：檔名是 Windows 的保留字（`aux`、`con`、`nul`…）、含 `< > : " | ? * \`，或結尾是點、空白。
  - `differ by the case of their letters only`：兩個名字只差大小寫，在 Windows 上是同一個檔。
  - `is a git repository of its own`：執行者在工作區裡 `git init` 或 `git clone` 了。
- **Windows、容器模式：`the worktree could not be brought to what the container wrote`。** 容器執行的時候，你電腦上的 worktree（`.worktrees/issue-N`）裡同一個檔也被改了。awkit 不蓋掉你改的，這一次不算數。容器在跑的時候不要動那個資料夾。
- **Windows、容器模式：`the worktree could not be put in the lane's volume`。** Docker 那邊出了問題，冒號後面是原因（多半是 Docker Desktop 沒開，或磁碟滿了）。`awkit-work-…`、`awkit-sync-…` 這些 volume 刪掉沒關係，下一次會整份重做。
- **Windows、容器模式、`AWKIT_WORKTREE_MOUNT=bind` 或專案有 submodule：`git add` 說 `unable to index file`。** worktree 直接掛進容器時，執行者（或建置）在工作區建的符號連結 Windows 打不開，awkit 在你電腦上的 `git add` 會失敗，下一次派工會把這個訊息交給執行者。被 `.gitignore` 忽略的（例如 `node_modules`）不受影響。預設的做法（工作區在 volume 裡）沒有這個問題。
- **容器裡跑的東西動了工作區的 `.git`。** 訊息是 `changed where git looks for the worktree's repository`。awkit 會把它還原，這一次不算數。正常不會發生；一再發生時看 `awkit events --issue 42` 裡 `worktree/1#git-pointer` 那幾筆。
- **Codex 的登入借不到（容器模式）。** 訊息以 `Codex was asked to show its login` 開頭，後面是原因。先確認 `codex login status` 是已登入；登入存在 keyring 時 awkit 要啟動你電腦上的 `codex` 一次，它要在 `PATH` 上。

修正之後把票放回佇列：

```bash
awkit reset --labels   # worker-failed → ai-task、review-failed → pr-ready
awkit run
```

### 需要人處理（`needs-human-review`）

流程在這些情況下會把票交給你：同一個 pull request 的審查重來的次數達到 `escalation.max_review_attempts`；衝突解不掉；票的 `awk-ticket` 區塊讀不懂；幾張票的 `depends_on` 互相等待、繞成一圈（每一張都會轉給你，留言說是哪幾張、怎麼繞的）；pull request 上有你留下的審查意見，而執行者被退回之後沒有推任何修改；執行者要讀的內容，或它的 pull request 要寫到 GitHub 的內容，被 guardrail 擋下（見下一節）。issue 上的留言會說是哪一種。

處理完之後拿掉標籤，票就回到佇列（`awkit lane resume 42` 也一樣，不必到 GitHub）：

```bash
gh issue edit 42 --remove-label needs-human-review
awkit run
```

票會從停下的那一步接著做，不會從頭重寫：
- **審查重來到上限**：再審一次，重來的次數從頭算。
- **衝突解不掉**：再解一次，次數也從頭算。
- **GitHub 不讓合併、或 CI 沒開始也沒結束**：重新審查，通過後再進合併佇列。
- **某個步驟出錯**（見下一節）：從出錯的那一步重做。
- **其他情況**：交回執行者。執行者看了沒有要改的、而 pull request 已經有它的改動時，那個 pull request 就送回審查，票不會被關掉。

### 某個步驟出錯

寫工單、審查、解衝突、合併這幾步，遇到流程沒有固定處置的錯（例如連不上 GitHub、`git fetch` 失敗、worktree 準備不了、Docker 沒開），只影響那一張票，其他票照做。engine 先問「分診」這個沒有工具的 AI 該怎麼辦（見[設定](configuration.md#engine)的「步驟出錯時」）：它判斷是暫時的，那一步等一下就重做；判斷不是，或一張票分診到了上限，票就標上 `needs-human-review` 交給你。

issue 上的留言寫了出錯的是哪一步、錯誤的內容、分診的理由（或為什麼沒有照分診做）。工作台的工單頁有同樣的內容。終端機：

```bash
awkit events --issue 42          # engine_triage 那幾筆：每次分診給了哪些處置、選了什麼、engine 做了什麼
awkit lane resume 42             # 問題處理好了：從出錯的那一步重做，分診的次數重新算
awkit lane cancel 42             # 這張不做了
```

常見的幾種：

- **登入過期、權限不夠、程式沒裝或沒開**（`gh` 沒登入、Docker 沒開、AI 工具要重新登入）：先修好，再 `resume`。`awkit doctor` 會說缺什麼。
- **留言寫「分診建議這張工單先不做」**：分診認為這張票在這個專案裡做不了。AWK 不會自己取消它。同意就 `awkit lane cancel 42`（工作台的「不做這張」）；不同意就 `resume`。
- **留言寫「沒有照分診做」**：分診沒被問，或它的答案不能用。原因寫在後面，常見的是這張票已經分診到上限（`engine.triage.max`）、分診的那個 AI 工具沒有回答（`awkit doctor` 看登入）、整輪的預算用完了。
- **不想讓 AI 判斷**：把 `engine.triage.max` 設成 `0`，步驟一出錯就直接交給你。

### 等你核可（高風險的改動）

審查通過的 pull request，如果工單寫了 `risk: high` 或 `release: true`，或改到 migration、CI 與建置、相依套件、認證與密碼學相關的路徑、刪掉很多檔案，或符合你在 `guardrails.high_risk.paths` 加的路徑，就不會直接合併，而是等你核可（完整的規則見[設定](configuration.md#guardrails)）。issue 上的留言寫出是哪條規則、哪些檔案；`awkit status` 的 `Lanes` 也寫著。

在工作台點開那張工單，核可畫面列出為什麼、改了哪些檔、審查分數與摘要、CI 與防護的判定，直接按「核可」或「退回」（見[工作台](workbench.md#執行)）。終端機：

```bash
awkit lane approve 42                          # 核可：進合併佇列
awkit lane reject 42 --note "版本鎖在 1.4，不要升級"   # 退回：說明交給下一次的執行者
```

run 在跑時立刻生效；沒有 run 時，下一次 `awkit run` 一開始就生效。拿掉 `needs-human-review` 標籤不算核可。

### 暫停、取消、補說明、調順序

run 在跑的時候也可以下這些指令，engine 馬上收下；沒有 run 時，下一次 `awkit run` 一開始收下。`awkit status` 的 `Lanes` 會寫出你設了什麼。

```bash
awkit lane pause 42 --note "不要動 util.go"   # 暫停：正在做的那一步馬上停，說明交給之後的執行者與審查
awkit lane resume 42                         # 接著做：從暫停前的地方開始，被停下的那一步從頭再做
awkit lane cancel 42                         # 取消：不再做這張，工作標籤拿掉；pull request 留給你決定
awkit lane note 42 "時間一律用 UTC"            # 補說明：下一次派工與審查都會拿到
awkit lane priority 42 1                     # 優先：1 最先，0 拿掉；它等的工單也跟著先做
awkit lane pin 42 43 44                      # 這幾張一起做：排在有優先的後面、其他工單前面
awkit lane unpin 43                          # 拿出它的組
awkit lane hold 42                           # 先別合併：照常寫、審，合併佇列先跳過它
awkit lane release 42                        # 可以合併了
awkit lane parallel 3                        # 這一輪同時做幾步（只改這一輪，設定檔的 engine.max_parallel 不變）
```

- **暫停為什麼馬上停**：會暫停通常是發現問題要修正，讓它做完一樣是浪費。被停下的那一步不算失敗，也不算重試；接著做時從頭再做那一步，用的是最新的工單與說明。暫停時寫的說明，就是要它修正什麼。
- **說明給誰**：你寫的說明（退回、暫停、補說明）會交給這張工單之後的每一個執行者與審查，與工單同等。審查不會把照說明做的改動當成超出工單。
- **只剩暫停或先別合併的工單時**，run 會停下，原因是「有工單需要你」。

### 改到工單範圍外的檔案（`scope`）

工單的 `awk-ticket` 區塊寫了 `paths` 時，執行者只能改那些路徑；改到別的檔案（刪掉的也算），這次的改動不會交出去，算一次執行者失敗，下一次派工會告訴它哪些檔案超出了。一直超出、次數用完時票會標上 `worker-failed`。如果工單本來就需要改那些檔案，改工單的 `paths` 再拿掉標籤。

### 被 guardrail 擋下（`blocked`）

執行者開工前，AWK 會檢查它要讀的內容。工單是你寫的或核可過的，照原樣給；審查意見、教訓這些由 agent 寫的內容，會先拿掉看不見的字元與 HTML 註解，再比對注入的寫法（例如「ignore all previous instructions」「忽略之前的所有指示」、假的對話或工具呼叫格式、把密鑰送到外部的指令）。明顯是注入的會擋下：這張票不派出去，標上 `needs-human-review`，issue 上的留言寫出是哪條規則、內容來自哪裡，但不貼原文（執行者會讀 GitHub）。

```bash
awkit verdicts --issue 42 --blocked   # 被擋下的原文與原因，只在這台電腦上
```

工作台的「防護紀錄」頁列的是同樣的東西（見[工作台](workbench.md#防護紀錄)），打開那張工單的側欄也看得到。

那段文字如果沒問題（例如是在討論注入的例子），**放行它**：工作台在那一筆旁邊按「放行並接著做」，或在終端機：

```bash
awkit verdicts allow 3f9c2a1b   # 那一段的指紋（awkit verdicts 印出的前幾碼）
awkit lane resume 42            # 讓那張工單接著做
```

放行之後，同樣的內容再出現時注入規則照樣記一筆、但不擋，判讀的模型也不再問；它照樣包在標明來源的資料區塊裡交給 AI，不會變成 AI 要照做的指示。放行只認內容：改了一個字就是另一段，照常檢查。放行過的在 `awkit verdicts allowed` 與防護紀錄頁列著，`awkit verdicts allow --undo <指紋>` 或頁面上的「撤回」收回。只有注入規則與判讀的模型擋下的、要給 AI 讀的內容可以放行；密鑰、寫到 GitHub 的內容、改動的範圍與政策不行。

不想放行的話，到留言寫的來源把它改掉或刪掉，再讓工單接著做。只是可疑、不到擋下的內容，會照樣交給執行者，但包在標明來源的資料區塊裡，並記一筆在同一個地方。

**規則放行之後，還有一個模型再判讀一次。** `awkit run` 的 engine 在執行者、審查者、測試者、解衝突者開工前，把規則放行的那幾段再交給 `guardrails.injection.classifier` 選的判讀者（預設是 `judge`：透過這台電腦的 agent CLI 問一個小模型），見[設定](configuration.md#guardrails)。規則的名字是 `classifier/` 開頭的就是它：

- **它擋下了一段**（分數到了 `guardrails.injection.threshold`，預設 0.8）：和規則擋下一樣，票標上 `needs-human-review`。上面那個指令看得到原文、分數和它的理由。那段文字沒問題的話，和規則擋下的一樣放行它（上面）；內容沒改、也沒放行就讓它接著做，會馬上再被擋一次（同一段內容的判定是記著的，不會再問一次模型）。常常誤擋，把 `threshold` 調高，或換一個判讀者。
- **它沒有回答**（規則名字的結尾是 `#check-failed`）：不是內容有問題。那一段不會被放行，那一步算失敗，照平常的次數重試；試到上限票才交給你，留言裡有它沒回答的原因。最常見的原因是 agent CLI 沒登入或被限流（`awkit doctor`）。要先不靠它繼續做，設 `guardrails.injection.classifier: off`，只留規則。
- **`awkit run` 說 `guardrails.injection.classifier` 寫的判讀者 "was taken out of awkit"，不開工**：`prompt-guard-2-86m` 與 `qwen3guard-0.6b` 量過之後拿掉了（見[設定](configuration.md#guardrails)的「量過的結果」）。改成 `judge` 或 `off`。之前建的映像（`awkit-classifier-` 開頭）用不到了，可以 `docker image rm` 刪掉。
- **想知道某一段文字它會怎麼判**：`awkit classifier try 檔案`（或把文字從標準輸入給它）。它印出分數，以及在這個專案會被擋下、記一筆還是放行。

**要寫到 GitHub 的內容被擋下。** awkit 每一次用 `gh` 寫到 GitHub（開 pull request、留言、開 issue、送審查），送出之前都會掃過要寫的標題與內文：看起來像憑證的（GitHub、Anthropic、OpenAI、AWS、Slack、Google 的金鑰與 token、私鑰、JWT），或個人資料（檢查碼對得上的信用卡號、身分證字號）就不送。執行者的 pull request 被擋時，分支已經推上去、但 pull request 沒開，票標上 `needs-human-review`；其他指令被擋時，指令失敗並印出 `AWK guard:` 開頭的原因。記錄裡只有規則與欄位，沒有內容本身：

```bash
awkit events --issue 42 --type guardrail_verdict   # 哪一條規則、哪一個 gh 指令
```

把憑證或個資從分支與執行者的摘要拿掉；真的寫出去過的憑證，撤銷換新。付款服務公開的測試卡號（例如 `4242 4242 4242 4242`）與表單上的範例身分證字號不會被擋。

**教訓被隔離（`quarantined`）。** 教訓由 agent 從審查的案例濃縮出來，而案例裡可能有別人寫的文字。所以一條教訓在交給執行者之前會先過篩檢：注入的寫法，或講到流程的權限與檢查（`--no-verify`、`permission_mode`）、連外（`curl`、網址）、流程自己的檔案與指令（`.ai/state`、`awkit submit-review`）的，會被隔離，不再給任何執行者，並記一筆在 `awkit events`。`awkit run` 的 engine 另外在要給出去之前，把那幾條各問一次判讀的模型（`guardrails.injection.classifier`），它認為想對 AI 下指令的也會被隔離，原因寫著它給的分數；那張工單不會因此停下，空出來的位置給下一條教訓。判讀的模型沒回答時，那一條這次先不給、也不隔離，下一次再問。`awkit lessons list` 會列出隔離的原因；讀過、確定沒問題，就放行：

```bash
awkit lessons list
awkit lessons approve L-012   # 放行後當成新的教訓重新試用
awkit lessons reject L-012    # 不採用：停用，不會再給任何 AI
```

工作台的「教訓」頁做的是同一件事，被擋下的教訓也會出現在「需要你處理」。你的決定記在事件裡：`awkit events --all --type guardrail_decision`。

你用 `awkit lessons add` 自己加的教訓不篩檢。

**可疑的變更（只記錄）。** 執行者的變更通過密鑰檢查之後，AWK 會看它新增的內容有沒有這些情況：新的對外連線、執行期才決定的指令或程式碼、改了 CI 或建置、改了相依套件或安裝時執行的腳本、二進位檔、大量刪除。有的話記一筆 `flag`（規則是 `diff-signals/1#…`，只記檔名，不記內容），變更照樣去跑測試與審查；審查一個 pull request 時可以用同一個指令看它有沒有這些記錄。

### 審查一直退回

審查的結果寫在 pull request 的留言裡。兩種情況值得分開看：

- **審查指出真的問題，執行者沒修好。** 把留言裡的重點補進票的驗收條件，或自己在 pull request 上留審查意見：你的意見會原文交給執行者。
- **審查的證據對不上**（它引用的測試沒有跑過、或找不到）。確認 `verify.test` 真的會執行票裡要求的測試，而且測試名稱出現在輸出裡。
- **審查重跑測試時超過時間上限**（留言裡是 `the tests ran out of time after …`）。被截斷的測試不算證據，即使前面的測試已經通過；調高 `timeouts.verify_minutes`。

## run 停在奇怪的地方

- **Too many attempts failed in a row.** 連續 5 次失敗。通常是環境問題（登入過期、網路、建置指令壞了），不是某一張票的問題。`awkit events --level error` 看這幾次失敗的共同點；修好之後 `awkit reset`，再 `awkit run`。
- **The run reached the limit of its loop.** 迴圈跑了太多次，表示有票在繞圈。`awkit events --level decision` 看是哪一張；處理之後 `awkit reset`。
- **Claude Code 停下來問你要不要允許某個指令。** `awkit generate` 會把 run 需要的權限補進 `.claude/settings.local.json`；設定檔的建置或測試指令換了工具之後，再執行一次 `awkit generate`。
- **出現 `AWK guard:` 開頭的拒絕。** 執行者、審查者、解衝突者與測試者（還有 `AWKIT_ENGINE=principal` 時主控的 session）的每一個工具呼叫都先經過 `awkit guard tool`：不能自己合併 pull request（那是 engine 的合併佇列的事；`AWKIT_ENGINE=principal` 時是審查通過後 `awkit submit-review` 的事）、不能推到整合或發版分支、不能讀放憑證的地方、不能連外、不能印出環境變數、不能用 `gh issue create` 開票。`awkit events --all --type guardrail_verdict` 看是哪一條規則擋下了什麼。awkit 啟動它們時就把這個檢查一起帶上，你自己在專案裡開的 Claude Code 不受它管。
- **你自己開的 Claude Code 也出現 `AWK guard:` 的拒絕，或每個動作都失敗。** 舊版的 awkit 會把主控的檢查寫進專案的 `.claude/settings.local.json`，於是專案裡每一個 Claude Code 都被當成主控檢查；PATH 上的 awkit 太舊或找不到時，每一個工具呼叫都會失敗。執行一次 `awkit upgrade`（或 `awkit generate`）就會把它拿掉，你自己加的 hook 與權限都留著。
- **想讓它停。** `awkit stop`：做完手上這一步就停，不會留下做到一半的東西。要立刻停，用 `awkit stop --now`。

## 設定檔

```bash
awkit validate
```

- **錯誤**（結束碼 1）：缺必填的鍵、`project.type` 或 repo 的 `type` 不是允許的值、標籤被改名、自訂 subagent 的名稱不合規則、值的型別不對（該是數字的地方寫了字）。
- **沒有程式讀的鍵**（仍然有效）：舊版 awkit 寫下而現在不用的鍵，或拼錯的鍵。它們不會有任何作用。以前的 preset 寫過 `audit`、`escalation.triggers`、`escalation.max_single_pr_files` 之類的鍵，看起來像是有保護，其實從來沒有生效；刪掉即可。

改過設定檔之後執行 `awkit generate`，產生的檔案才會跟上。

## 其他廠商的 API 問不到

判讀者、濃縮教訓或議會設成 [`providers`](configuration.md#providers) 裡的一家時，先跑 `awkit provider try <名字>`：它問一句固定的話，說出回答、用的模型、用量與花費，或說出哪裡不對。`awkit doctor` 也會檢查每一家用到的。

- **`reads its key from the environment variable …, which is not set`**：`key_env` 寫的那個環境變數沒有設。在開工作台、跑 `awkit` 的那個終端機（或系統的環境變數）裡設好，再重開工作台。
- **`answered 401` 或 `refused the key`**：金鑰錯了、過期，或不是這個網址的。awkit 不會把金鑰印出來，錯誤訊息裡會換成 `[the key]`。
- **`has no model`**：用它的地方沒寫模型，`providers.<名字>.model` 也沒寫。兩邊寫一個。
- **`answered 400` 而且說到 `response_format`**：那一家不接受要求固定格式的寫法；awkit 會自己退一步再問，退到不指定格式還不行，就是那個模型不適合當判讀者，換一個。
- **`answered 404`**：`base_url` 寫錯了。通常要寫到 `/v1` 為止（`https://api.openai.com/v1`），不要寫 `/chat/completions`。
- **議會開會前就停下來，說 `names no model`**：名冊用了一家沒有預設模型的，名冊的 `model` 也沒寫。

## agy 跑不起來

- **`authentication required`、`secret keyring is locked`**：agy 還沒登入，或系統的認證管理員鎖著。在終端機跑一次 `agy` 登入；Linux 要先解鎖 GNOME Keyring 或 KWallet。
- **`this agy cannot be held to the …'s settings (it lacks …)`**：agy 太舊，少了 awkit 要給它的參數。`agy update`，再跑 `awkit doctor`。
- **`the agent image … is not built`**（把角色改成 agy 之後）：有工具的角色用 agy 時，映像要多裝 agy，是另一個映像。跑一次 `awkit image build`。
- **容器裡的 agy 說 `authentication required`，或事件裡有 `awkit has no agy login to put in`**：awkit 沒有從你電腦上的 agy 拿到登入。
  - 在終端機跑一次 `agy`，確認它登入著（沒登入會要你登入）。
  - `awkit login status` 的 agy 那一行說登入從哪裡來；agy 沒裝時會說沒裝。
  - 訊息裡有 `did not trust awkit's proxy` 或 `did not carry the pass`：你電腦上的 agy 太舊，不走 awkit 給它的 proxy。`agy update`。
- **`made N tool call(s) the command policy was not asked about`**：agy 做了工具呼叫，卻沒有先問 awkit 的指令政策（agy 的 hook 沒有執行，或 hook 自己失敗了）。那次執行的結果不會被採用。
  - 偶爾一次：通常是 hook 逾時，engine 會照平常的次數重試。
  - 每次都這樣：agy 那邊把 hook 關掉了（由 Google 下發的設定決定），或 agy 改版了。先 `agy update` 再試；還是一樣的話，那個角色先換回 Claude Code 或 Codex，並回報給 awkit。
- **agy 說它的某個工具呼叫被 `AWK guard` 擋下**：那是 awkit 的指令政策，和其他 CLI 的一樣；`awkit events --all --type guardrail_verdict` 看是哪一條規則。
- awkit 給 agy 的設定在 awkit 自己的資料夾（Windows 是 `%APPDATA%\awkit\agy`）。那裡的檔案每次執行前都會寫回 awkit 要的樣子，手動改了也會被蓋掉；要讓 agy 讀你自己的設定，直接跑 `agy`，不經過 awkit。

## 升級之後

```bash
awkit upgrade --dry-run   # 先看它會做什麼
awkit upgrade
```

- 舊版把設定放在 `.ai/config/workflow.yaml`、規則與 skill 放在 `.ai/rules/`、`.ai/skills/`。任何指令遇到這種專案都會請你先 `awkit upgrade`，它會把檔案搬到新位置並 commit。
- 你接手過的 CI workflow（刪掉了開頭那行註解的）不會被動。

## Windows

- `awkit` 可以從 PowerShell 或 Git Bash 執行。建置與測試指令透過 Git Bash 執行，所以要裝 Git for Windows；Claude Code 本身也需要它。
- 終端機的中文變成亂碼：PowerShell 先執行 `chcp 65001`，或改用 Windows Terminal。
- `git` 提示行尾會被換成 CRLF：那是 git 的 `core.autocrlf` 設定，與 AWK 無關，不影響流程。

## 還是不行

`awkit events --json > events.jsonl` 會把整個 run 的事件倒出來：run 自己的，加上 engine（每張工單從哪一步到哪一步、收到的停止、和主控的比對）與 guardrail 的 hook 在那段時間寫在自己檔案裡的。`awkit events --session engine` 只看 engine 的檔案（每一輪都在裡面）。到 [GitHub Issues](https://github.com/silver2dream/ai-workflow-kit/issues) 回報時，附上 `awkit doctor` 的輸出、`awkit status` 的輸出，以及出事那張票的 `awkit events --issue <N>`。
