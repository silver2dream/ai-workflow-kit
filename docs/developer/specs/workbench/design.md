# 工作台 — 設計

## 4c 名冊的角色範本（先於 4b 做）

### 要解決的事

設定頁「議會名單」的「加一個角色」只給一張空白表單：名稱、代號、立場、負責的文件都要自己寫。擁有者在 2026-12-08 看到時問：企劃、前端、後端那些角色呢？為什麼沒有預設的可以選？

現況：

- 新專案的名冊照 preset 來（`internal/council/rosters/*.yaml.tmpl`）：
  - generic 四個角色：Product Owner、User Advocate、Architect、Skeptic。
  - godot-go 六個角色：Producer、Game Designer、Numerical Designer、Writer、Tech Lead、QA。
- 從 #253 議會第一版起，兩個 preset 都沒有分前端與後端：技術文件由 Architect 或 Tech Lead 一個人負責，每個 repo 一份。
- 名冊的規則（`Roster.Validate`）：
  - 同一個路徑只能有一個角色負責。一個角色的資料夾裡，可以有另一個角色負責的檔。
  - 正好一個角色裁定（`decides`），正好一個角色排工單（`plans`）。

### 做法

**角色庫**（`council.RoleTemplates(repos)`）：可以加進名冊的角色，每個都已經寫好立場與負責的文件。

- 來源：
  - 兩個 preset 名冊裡的角色：用這個專案的 repo 寫出來，所以負責的 repo 文件是這個專案的。
  - 新的 `rosters/library.yaml.tmpl` 裡的角色：
    - 前端工程師（`frontend`）、後端工程師（`backend`）。
    - UI 設計（`ui-designer`）：畫面、互動、元件。
    - 資安（`security`）。
- 立場照現有 preset 的寫法，用英文寫給模型讀。名稱（`title`）也照 preset，用英文。
- 每個角色另外有給人看的中文名稱與一句說明（例如「後端工程師：伺服器、API、資料怎麼存」），只在挑選時顯示。
- 負責的文件：
  - 前端 `docs/frontend/`、後端 `docs/backend/`、UI 設計 `docs/ui/`、資安 `docs/security/`。
  - 都不和 preset 的路徑撞，也不和 repo 的工程文件（`<repo>/docs/`）撞。那份還是 Architect 或 Tech Lead 的。
- 角色庫裡的角色都不裁定、也不排工單。名冊裡已經有人負責這兩件事，換人在表單上勾。
- 同一個代號只出現一次：兩個 preset 都有的，用先出現的那個。

**伺服器**：設定頁讀的 `SettingsView` 多一個 `role_templates`，用設定檔裡的 repo 算出來。

**頁面**：「加一個角色」打開一個清單，分三組：

- 通用：產品負責人、使用者代言人、架構師、找漏洞的人、資安。
- 遊戲：製作人、遊戲企劃、數值企劃、文案、技術負責人、QA。
- 工程與設計：前端工程師、後端工程師、UI 設計。

每個寫中文名稱、一句說明、會負責的文件。最下面是「空白角色」，就是現在的那張空白表單。

選了之後，名稱、代號、立場、負責的文件帶進一張新的角色表單，和其他角色一樣可以改：

- 名冊裡已經有同一個代號的角色，那一項不能選，寫「已在名單裡」。
- 會負責的文件裡，已經有別的角色負責的那幾項不帶進來，表單上說哪幾項因為這樣沒帶。

新專案（4b）的表單之後也從同一份角色庫挑。

### 不做的

- 不改兩個 preset 的預設名冊：generic 不知道專案是不是網站，預設不放前端與後端。
- 不讓人另存自己的範本：名冊本身就在 repo 裡。

### 驗證

- Go：
  - 角色庫的每個角色都寫得出來、代號不重複、立場不是空的、負責的路徑合規則（`checkOwnedEntry`）。
  - 每個角色加進兩個 preset 的名冊（扣掉已經有人負責的路徑）之後，名冊都還通過 `Validate`。
  - 伺服器回 `role_templates`。
- 網頁：從範本加一個角色的規則（代號、扣掉的路徑、不裁定不排工單）。
- 真的 `awkit ui`，兩種寬度：從清單加後端工程師、加一個已經在名單裡的、加空白角色；存檔前的檢查不報錯。

### 實作（4c，2026-12-08）

照設計做。

- **角色庫**：`internal/council/templates.go` 的 `RoleTemplates(repos)`。preset 從內嵌的 `rosters/` 讀，generic 排第一；一個 preset 的名冊寫不出來（例如 repo 在專案外面），就連它的角色一起略過。新角色在 `internal/council/roles/library.yaml`。
- **伺服器**：設定頁的 `SettingsView.role_templates`，由 `internal/settings` 的 `RoleTemplates(files)` 用設定檔的 repo 算出來；專案還沒有名冊時也有。
- **頁面**：
  - 中文名稱、說明、分組放在頁面那一側（`web/src/pages/settings/roles.ts`），伺服器只給代號、英文名稱、立場、負責的文件與來源。頁面沒有中文說法的角色，用它的英文名稱、放在「通用」。
  - 「加一個角色」的對話框在 `RosterForm.tsx`（`AddRole`）。伺服器沒給角色庫時，按下去直接加空白角色，和以前一樣。
  - 新角色記著哪幾項沒帶進來（`DraftRole.dropped`），只在表單上顯示，送出前拿掉；改了負責的文件，這段說明就收起來。

驗證：

- Go：`internal/council` 的四個測試：
  - 14 個角色、順序、每個都合規、架構師負責的是這個專案的 repo 文件。
  - 每個角色加進三種專案的預設名冊（扣掉已經有人負責的路徑）後，名冊都還通過 `Validate`。
  - preset 寫不出來時只剩角色庫的四個。
  - 角色庫本身不裁定、不排工單。
- 工作台的設定測試也檢查回傳的角色庫。
- 網頁：vitest 5 個。
- 真的 `awkit ui`（`p4c/wb/check.sh`），1366 與 390 兩種寬度，專案有名冊（其中一個自己的角色負責 `docs/backend/`）與沒有名冊兩種情況，共 98 項全過：
  - 分組與 14 個角色、已在名單裡的不能選。
  - 對話框不超出畫面、窄螢幕捲得到最後一張、Esc 關掉不加。
  - 選後端工程師帶進名稱、代號、立場與焦點，不裁定、不排工單，被佔的 `docs/backend/` 沒帶進來並說明。
  - 選過的不能再選；選遊戲企劃；空白角色照舊要求立場。
  - 整張表沒有錯。
  - 沒有 console 錯誤。

## 4b 新專案

### 要解決的事

工作台現在只收已經用 `awkit init` 設定過的資料夾（`ResolveProject` 要有 `.ai/config.yaml`，專案頁也這樣寫）。一般使用者要開新專案，還是得開終端機，做這幾件事：

1. `awkit init` 回答問題。
2. `git init`，第一個 commit。
3. 在 GitHub 建 repo，接上 `origin`。
4. 推上 main 和 develop。開工前的檢查要 `origin` 上有整合分支（`CheckIntegrationBranch`）。

`awkit init` 自己不碰 git：不 init、不 commit、不推，最後的摘要只叫人自己做。程式裡也沒有任何地方建 GitHub repo，或第一次推上分支。

### 做法

分兩段，因為兩段的性質不同：

- **在這台電腦上設定好**：只動那個資料夾，幾秒鐘做完。由伺服器在請求裡直接做，做完就把專案加進清單。
- **連上 GitHub**：要連網路，而且會在 GitHub 上留下東西。照工作台既有的做法另起一個程序（`awkit detach`），把進度寫進紀錄，頁面跟著看。關掉工作台，它也會做完。

兩段都可以單獨重做：做到一半失敗，再按一次，會從沒做完的地方接著做，已經做好的不重做。

#### 第一段：在這台電腦上設定好

`POST /api/new`。輸入是資料夾的完整路徑，加上表單的答案。

1. **資料夾**
   - 不存在：它的上一層要存在，只建這一層。
   - 已經有 `.ai/config.yaml`：不重寫設定，直接往下做 git 那一步。這樣「`awkit init` 做過、git 還沒弄」的資料夾也能用。
   - 舊的檔案位置（`.ai/config/workflow.yaml`）：不做，說要先 `awkit upgrade`。
   - 有檔案、但不是 git repo：不做，說要先在終端機 `git init`，把要的檔案 commit 好再來。裡面的檔案該不該進版控、有沒有密鑰，awkit 判斷不了。
2. **寫入 AWK 的檔案**：`install.Install`，和 `awkit init` 同一個函式。答案對應到 `install.Options`：preset、骨架、執行者、分支、已經決定的事（`Answers.Decided`）、contract 放哪（多個 repo 的 preset 才有）。
3. **git**（新函式 `install.SetUpGit`，可以重做）：
   - 不是 git repo：`git init`，第一個分支就叫發版分支（預設 `main`）。
   - commit：只放 AWK 寫的檔案，用明確的路徑：設定、名冊、`.claude/` 裡 kit 的檔與起始規則、`CLAUDE.md`、`AGENTS.md`、`.gitignore`、`.gitattributes`、產生的 CI workflow、骨架的檔案。commit 訊息 `[chore] set up AWK`。
     - 已經 commit 過、沒有變的，就不再 commit。
     - 人自己其他還沒 commit 的改動不碰。
   - 只在發版或整合分支上 commit，或 repo 還沒有任何 commit 時。HEAD 在別的分支就不做，說要先切回去。
   - 整合分支不存在：從發版分支建出來。只有一條主線（兩者同名）時，不建。
   - git 的 `user.name`／`user.email` 沒設，commit 會失敗：照實說，附上設定的指令。
4. **加進工作台的專案清單**，回傳專案的 id。

#### 第二段：連上 GitHub

新指令 `awkit connect`，在終端機也能用。工作台以 `awkit detach` 執行它。

- `awkit connect --create <owner>/<name>`：用這台電腦的 gh 建一個**私人** repo，接成 `origin`，再推分支。
  - gh 要已登入，`owner/name` 不能已經存在。
  - 用 `gh repo create <owner>/<name> --private --source . --remote origin`：remote 用 https 還是 ssh，照 gh 自己的設定。
  - 只建私人的，沒有公開的選項。
- `awkit connect --remote <url>`：專案還沒有 `origin` 時，接上一個已經有的 repo，再推分支。
- `awkit connect`：已經有 `origin`，只推分支。
- **推分支**：發版分支與整合分支（從設定讀），`origin` 上沒有的才推（`git push -u origin <分支>`）。
  - `origin` 上已經有、內容和這裡不同：不動它，照實說。
  - 不 force push，不推別的分支。
- **重做**：`origin` 已經指向 `<owner>/<name>` 時，不再建 repo，直接往下做。所以建好了、推失敗，再按一次就只推。
- **紀錄**：`.ai/state/connect.json`，結構和 `awkit settings apply` 的一樣：程序、狀態、正在哪一步、原因、最後幾行輸出、時間。
  - 步驟：`check`、`create` 或 `remote`、`push <分支>`、`done`。
  - 串流多一個 `connect` 區塊，頁面會跟著更新。
  - 同一個專案同時只有一個在跑。

**先問他。** 在 GitHub 上建 repo，只在人明確確認之後做：

- 頁面上要勾「在 GitHub 建立 `<owner>/<name>`（私人）」才能送出。
- 伺服器端也檢查：請求裡的 `confirm` 要和 `create` 一字不差，不然拒絕。

接上已經有的 repo、推分支，也會在確認頁列出來，人按了才做。

### 頁面

專案頁多一個「新專案」按鈕。沒有任何專案時，它就是頁面上主要的那個按鈕。按了進到 `#/new`（不屬於任何專案），由上往下四段：

1. **資料夾**：輸入完整路徑，伺服器看了之後（`POST /api/new/inspect`）說它看到什麼、接下來會做什麼。
   - 看的項目：
     - 資料夾在不在、是不是空的。
     - git：是不是 repo、有沒有 commit、目前在哪個分支、有沒有沒 commit 的改動、`origin`。
     - 有沒有 AWK 的設定（新的或舊的位置）、本機與 `origin` 上的分支。
     - 有沒有專案自己的規則（`install.HasOwnRules`）。
     - 這台電腦上的 claude、codex、gh：gh 有沒有登入、登入的是誰。
   - 已經設定過 AWK、git 也好了的資料夾：直接「加入」。
2. **專案**：名稱（預設資料夾名）、preset（generic／godot-go，各一句說明）、要不要骨架（godot-go）、誰寫程式（codex／claude-code）、整合與發版分支、已經決定的事（每個 repo 一欄，可以空著）。
   - 預設值和 `awkit init` 一樣：執行者看這台電腦上有哪個 CLI。
   - 分支：已經有 repo 的，照 `install.DetectBranches`；新的是 develop 與 main。
3. **GitHub**，三選一：
   - 已經有 `origin`：只用它，這一段只顯示網址。
   - 「用我的 gh 帳號建一個私人 repo」：owner 預設是 gh 登入的帳號，名稱預設是資料夾名。gh 沒登入時不能選，並說要在終端機 `gh auth login`。
   - 「我已經有一個空的 repo」：輸入網址。
   - 「先不連」：專案照樣建好。開工前的檢查會說缺 remote；專案的總覽多一張「連上 GitHub」卡，同一份表單，之後再連。
4. **確認**：列出每一件會做的事，再按「建立專案」：
   - 會寫哪些檔。
   - git 要做什麼：init、commit 哪些檔、建哪個分支。
   - GitHub 上要建哪個 repo、要推哪幾條分支。

按下去之後同一頁顯示進度：第一段的結果，然後第二段的每一步。做完是「打開專案」，並說接下來要做什麼：

- 健康檢查：Docker、代理的映像、登入。
- 規劃。

失敗時說在哪一步、為什麼，按「再試一次」從那裡接著做。

健康檢查裡「Git Remote」或「Integration Branch」沒過的那一項，也連到「連上 GitHub」那張卡。

### 不做的

- 公開的 repo。
- 為一個還有別的檔案、但不是 git repo 的資料夾決定哪些檔要進版控。
- 改 `awkit init` 的行為：終端機照舊。它最後的摘要在沒有 `origin` 時多提一句 `awkit connect`。

### 驗證

- Go：
  - `SetUpGit` 的每種資料夾：空的、新的 repo、已經有 commit、有人自己的改動、在別的分支、還沒有 commit、重做。
  - 檢查資料夾的每種結果。
  - `awkit connect` 用替身 gh：建 repo 時在暫存資料夾建一個 bare repo 當 `origin`。要驗的有：
    - 推分支。
    - 已經存在的 repo。
    - 建好之後重做。
    - `origin` 上已經有、內容不同的分支。
    - 不確認就不建。
  - 伺服器的各個位址。
- 網頁：表單的規則、確認頁列的事、進度的說法。
- 真的 `awkit ui`，用替身 gh，兩種寬度：從空資料夾建到能打開；已經 init 的資料夾；不能做的三種資料夾；建好之後在 GitHub 那一步失敗、再試一次；先不連、之後從總覽連。
- 真的 GitHub：建一個私人 repo，要先問擁有者。

### 實作（4b，2026-12-08）

照設計做，以下是和設計不同、或設計沒寫到的地方。

- **紀錄的位置**：`.ai/state/connect/connect.json`，和它的 log 放在自己的資料夾，不是 `.ai/state/connect.json`。放在 `.ai/state/` 下一層會被當成 run 的狀態，串流的 `status` 區塊會跟著動。
- **`awkit connect` 也會建整合分支**：發版分支在、整合分支這裡和 `origin` 都沒有時，從發版分支建出來再推。這樣終端機用 `awkit init`、自己 commit 之後，直接 `awkit connect` 也能用，不必先 `git branch develop`。和 `SetUpGit` 是同一條規則。
- **讀 `origin` 讀設定值本身**（`git config --get remote.origin.url`），不是 `git remote get-url`：後者給的是 `url.<base>.insteadOf` 改寫過的位址，拿來比對 `owner/name` 會對不上。
- **`awkit init` 做過、還不是 git repo 的資料夾**：設計說「直接往下做 git 那一步」，但它也符合「有檔案、不是 git repo」那條。定成：裡面只有 AWK 的檔案（`install.AWKPaths`，任何 preset 的起始規則）和骨架的檔案（`install.Scaffold` 的 dry run 認得的）時照樣做，commit 也只放這些；有別的檔案就照「有檔案」那條擋下，並列出前幾個檔名。已經有 commit 的 repo，骨架路徑上的檔案算是人自己的，不放進 commit。
- **多一種擋下的原因 `config`**：設定檔在、但讀不懂。
- **看資料夾不連網路**：`origin` 上的分支用 git 上次 fetch 時記下的（`refs/remotes/origin/*`），不跑 `git ls-remote`。gh 登入的是誰另外問（`GET /api/github`），表單打開時問一次。
- **GitHub 那段是四選一**：多了「用資料夾已經接上的 repo」（資料夾已經有 `origin` 時只有它和「先不推」）。
- **啟動時先寫一筆紀錄**：伺服器啟動 `awkit connect` 後，用它的 pid 寫一筆「開始中」的紀錄（只在還沒有紀錄時建立；程序自己的紀錄整個換掉它）。程序在寫第一筆之前就不見了，頁面會說停了、可以再試，不會一直顯示「開始中」。
- **頁面只認這次開始之後的讀取**：開始之前送出、之後才回來的讀取，可能是上一次的紀錄，丟掉不用（`useConnection`）。這是頁面測試抓到的。
- **git 推不上去時**：判斷是登入的問題（`terminal prompts disabled`、`Authentication failed` 等），叫人跑一次 `gh auth setup-git`。`awkit connect` 自己設 `GIT_TERMINAL_PROMPT=0`：它在背景跑，沒有終端機可以問帳密。
- **人給的資料夾不進 git 的參數**：看資料夾與 `SetUpGit`（以及 `DetectBranches`）讓 git 在那個資料夾裡跑（`cmd.Dir`），不用 `git -C <資料夾>`；路徑在被任何地方拿去用之前先檢查（完整路徑、沒有 `..`），和加入專案一樣。新專案的 git 照剛寫好的設定檔裡的分支設定，不直接用表單送來的值；`SetUpGit` 自己也檢查分支名稱，git 會當成選項讀的名字（手改過的設定檔可能有）擋下。這兩處是 CodeQL 在這個 PR 上抓到的。
- **專案內的「連上 GitHub」**是 `#/p/<id>/connect`，不在側邊欄，從總覽的卡片與健康檢查的那兩項進去。總覽的卡片只在沒有 `origin` 時出現；`origin` 上少了分支，由健康檢查的「Integration Branch」帶過去。
- **順手修的 5.5 遺留**：`awkit init --dry-run` 與 `awkit upgrade --dry-run` 不再列出 kit 已經沒有的 `.claude/agents/`。`awkit init` 的摘要在沒有 `origin` 時多一步 `awkit connect`，commit 訊息改成和工作台一樣的 `[chore] set up AWK`。

驗證：

- Go：
  - `internal/install`：`SetUpGit` 的空資料夾、使用中的 repo（人自己 staged 與沒 staged 的改動都原封不動）、在別的分支、還沒有 commit、在別的 repo 裡、整合分支從 `origin` 的建、git 不認得人、專案的 `.gitignore` 忽略了 AWK 的某個檔（那個檔不放進去，其他照放）；`AWKPaths`；表單共用的檢查與預設。
  - `internal/connect`（替身 gh 在暫存資料夾建 bare repo，`insteadOf` 指過去）：建 repo 與推分支、重做不再建也不再推、推到一半失敗後重做只推剩下的、git 登入不了、GitHub 上已經有同名的、`origin` 上的分支和這裡不同、接上已有的 repo、`origin` 是別的 repo、建整合分支、十種不能開始的情況、名稱與網址的檢查。
  - `cmd/awkit`：`awkit connect` 的用法、接上與重做、沒有 `origin`、一次只跑一個；`awkit init` 摘要的新一步。
  - `internal/workbench`：每種資料夾看起來的樣子與九種擋下的原因；從無到有（設定、規則裡已決定的事、只 commit AWK 的檔）、加骨架、`awkit init` 做過的、表單的每種錯、擋下的資料夾不寫任何東西、git 不認得人；`/api/github`；`/connect` 不勾確認不建、名稱不一字不差不建、一次一個、開始中的紀錄、程序不見了；串流的 `connect` 區塊。
- 網頁：vitest，`lib/newproject` 的規則 19 個、新專案頁的流程 4 個（建好並連上、擋下、git 不認得人再試、連線失敗再試）。
- 真的 `awkit ui`（`p4b/wb/check.sh`，替身 gh、自己的 git 設定與工作台設定檔），1366 與 390 兩種寬度，82 項全過：
  - 專案頁的「新專案」；四種擋下的資料夾都說原因、沒有表單、什麼都沒寫。
  - 從不存在的資料夾到 GitHub：名稱預設、骨架預設勾、分支名稱的錯、repo 名稱的錯、沒勾不能送、改名稱要重勾、確認頁九步；做完 GitHub 上有 main 與 develop、只有一個 commit、工作目錄乾淨、骨架在 commit 裡、已決定的事在規則裡、gh 建的是私人的；打開專案、總覽沒有「連上 GitHub」卡。
  - GitHub 上已經有同名的（390）：專案照樣建好、說原因、到連上頁改名字再連，原來那個 repo 沒被動。
  - `awkit init` 做過的資料夾（1366）：不問設定、先不連、總覽出現卡片、健康檢查連到連上頁、接上一個還不存在的 repo 失敗、建好之後再試一次成功、卡片消失。
  - 已經在清單裡的資料夾給「打開它」。
  - git 不認得人：說出設定的指令、可以再試、AWK 的檔寫好了但沒有 commit、沒有加進清單。
  - 表單、進度、失敗、連上頁在 390 都不超出畫面；沒有 console 錯誤。
- 沒做：在真的 GitHub 上建 repo（要先問擁有者）。
