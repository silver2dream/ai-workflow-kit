# 開工前的檢查：說對、說中文、做得到 — Tasks

設計：[`design.md`](design.md)

- 一項一個 pull request，含測試與文件；對 `develop` 開，CI 要綠。
- 介面要在真的 `awkit ui` 上點過，至少兩種寬度，用擁有者真實會遇到的狀況（執行環境沒建、有沒 commit 的變更、之前留下的東西）。

---

- [x] C1 檢查說得對、說中文、做得到（#354）
  - `internal/healthcheck`：`Check`、`Kind[F]`、`Find`、`Said`、`Catalog`。
  - `kickoff` 與 `doctor` 的每一項檢查改用它；`doctor.Setup` 照代號說 git status；寫入權限問不到帳號時留空。
  - 目錄寫成 `web/src/lib/checks.catalog.json`（Go 測試對它）。
  - 工作台：`CheckView` 的代號與事實；建立執行環境（建、看、停、輸出）；清掉之前留下的。
  - 頁面：`checks.ts` 的話與處理方式；執行頁的「開工前要先處理」；健康檢查頁。
  - 文件：使用說明的健康檢查與執行頁、架構。
