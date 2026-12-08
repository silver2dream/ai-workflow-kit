# 工作台 — Tasks

設計：[`design.md`](design.md)

- 一項一個 pull request，含測試與文件。
- 介面要在真的 `awkit ui` 上點過，至少兩種寬度（`docs/developer/contributing.md`）。
- 碰真的 GitHub（建 repo、開 issue）之前，先問擁有者。

---

- [x] 4c 名冊的角色範本（先於 4b）
  - 「加一個角色」先從角色庫挑：兩個 preset 的角色，加上前端、後端、UI 設計、資安；選了就帶進名稱、代號、立場、負責的文件
  - 設計在 `design.md` 的「4c 名冊的角色範本」（2026-12-08，擁有者問「企劃和前端還有後端那些角色呢？為什麼沒有預設的可以選？」之後寫，動工前）
  - 做完了（2026-12-08），`design.md` 的「實作（4c）」，照設計做。驗證：Go 與網頁的測試；真的 `awkit ui` 兩種寬度 98 項
  - 完成：#340
- [x] 4b 新專案
  - 從空資料夾在工作台設定好一個專案，連上 GitHub，推上 main 與 develop
  - 設計在 `design.md` 的「4b 新專案」（2026-12-08，讀過 `awkit init`、工作台的專案清單與背景工作之後寫，動工前）：
    - 第一段由伺服器在請求裡做：檔案（`install.Install`）、git（新的 `install.SetUpGit`：只 commit AWK 的檔、建整合分支，可以重做）、加進清單。
    - 第二段是新指令 `awkit connect`，工作台在背景執行：建私人 repo 或接上已有的、只推 `origin` 上沒有的分支、不 force、可以重做、進度寫 `.ai/state/connect.json`。
    - 建 repo 要人在頁面上勾確認，伺服器也核對。
    - 頁面是 `#/new` 的四段表單與進度；總覽與健康檢查有「連上 GitHub」。
  - 做完了（2026-12-08），`design.md` 的「實作（4b）」，和設計不同的地方寫在那裡。驗證：Go 與網頁的測試；真的 `awkit ui` 用替身 gh，兩種寬度加上 git 不認得人的一組，82 項。真的 GitHub 上建 repo 還沒做，要先問擁有者
  - 完成：#341
