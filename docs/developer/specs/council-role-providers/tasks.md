# 議會的角色各自選誰回答 — Tasks

設計：[`design.md`](design.md)

- 一項一個 pull request，含測試與文件；對 `develop` 開，CI 要綠。
- 介面要在真的 `awkit ui` 上點過，至少兩種寬度。
- 用真的模型開會之前，先問擁有者。

---

- [x] R1 角色各自選誰回答（#352）
  - 名冊：角色的 `provider`；補聲音的規則；想多深照角色的那一家檢查；`CheckProvider`、`UseModels`、`Providers()`。
  - `Voice` 帶 `Provider`；`Asking` 照聲音選；拿掉 `ClaudeCLI`。
  - `provider.Ready`；`awkit plan` 開會前建好並確認每一家。
  - 接續的會：角色的三個聲音欄位一起照現在的名冊。
  - 設定：讀寫、合併、存檔前的檢查；頁面的每個角色「誰來回答」。
  - 會議頁的角色寫是哪一家；`awkit doctor` 的使用者算進角色。
  - 文件：設定的名冊一節、使用說明、架構。
