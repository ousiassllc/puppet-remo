// ライブ操作（#313）の E2E。実際の Chromium で、テスト専用サーバー（偽の platform・台本つきの OpenAI の Model・偽の OpenAI Realtime）に対して操作する。
// どの OpenAI にも通信しない（モデルも文字起こしも、サーバーの中の偽物）。偽の platform なので、Windows 実機の代わりにならない
// （マイクの許可・オーバーレイの描画・クリックスルーは実機スモーク docs/operations/smoke-windows.md §4.22）。
// 待ち合わせは Playwright の自動待機・web-first アサーション・expect.poll だけで、固定時間の待機は使わない。
import type { Page } from "@playwright/test";
import { expect, host, live, test } from "./helpers";
import { guiURL } from "./env";

test.beforeEach(async () => {
  await host.reset();
  await host.identify("registered");
});

// 偽アプリ T の本文の中。台本のクリック・印の座標（偽のモニターは縮小しないので、縮小座標と物理座標は同じ）。
const CLICK = { x: 300, y: 250 };

// 開始ボタン・入力欄・状態パネル。
const panel = (page: Page) => page.locator("#live-panel");
const controls = (page: Page) => page.locator("#live-controls");

async function startByText(page: Page, text: string, mode?: "act" | "guide"): Promise<void> {
  if (mode === "guide") {
    await page.getByRole("radio", { name: /教えるだけ/ }).check();
  }
  await page.locator('[data-live-form="start"] input[name="text"]').fill(text);
  await page.locator('[data-live-form="start"] button[type="submit"]').click();
  await expect(controls(page)).toHaveAttribute("data-live-active", "true");
}

async function say(page: Page, text: string): Promise<void> {
  await page.locator('[data-live-form="say"] input[name="text"]').fill(text);
  await page.locator('[data-live-form="say"] button[type="submit"]').click();
}

async function clicksAndText(): Promise<string[]> {
  return (await host.inputs()).filter((c) => ["Click", "Button", "Text", "Key"].includes(c.method)).map((c) => c.method);
}

// ページに効いている Permissions-Policy が、マイクを許すか（DOM の型定義に permissionsPolicy が無いので Reflect で読む）。
async function microphoneAllowed(page: Page): Promise<boolean | null> {
  return page.evaluate(() => {
    const policy: unknown = Reflect.get(document, "permissionsPolicy") ?? Reflect.get(document, "featurePolicy");
    const allows: unknown = policy && Reflect.get(policy, "allowsFeature");
    return typeof allows === "function" ? Boolean(allows.call(policy, "microphone")) : null;
  });
}

// モデルが「応答を待っている」（block の台本の 2 手目）まで待つ。ここまでで、1 手目の印は出ている。
async function waitForBlocked(): Promise<void> {
  await expect.poll(async () => (await live.model()).blocked).toBe(true);
}

test.describe("tailnet 経由のブラウザ（文字だけ）", () => {
  test("声が使えない理由が画面に出て、マイクのボタンも声のルートも無い", async ({ page }) => {
    await page.goto("/live");
    const reason = page.locator('[data-voice-reason="host_only"]');
    await expect(reason).toBeVisible();
    await expect(reason).toContainText("ホストの PC の画面だけ");
    await expect(page.locator("remo-live-voice")).toHaveCount(0);

    await test.step("Permissions-Policy でマイクが閉じている", async () => {
      const allowed = await microphoneAllowed(page);
      expect(allowed).toBe(false);
    });

    await test.step("声のルートはリモートのルーターに無い（404）", async () => {
      const results = await page.evaluate(async () => {
        const call = async (method: string, path: string) => (await fetch(path, { method, headers: { "X-Puppet-Remo": "1" } })).status;
        return [await call("POST", "/live/voice"), await call("PUT", "/live/voice/consent"), await call("GET", "/live/voice/x"), await call("POST", "/live/voice/x/audio")];
      });
      expect(results).toEqual([404, 404, 404, 404]);
    });
  });

  test("文字で指示 → 印が指した場所に出る → クリック → 入力 → 完了（指示 1 回で最後まで）", async ({ page }) => {
    await page.goto("/live");
    await startByText(page, "メモ帳を開いて今日の日付を書いて");

    await test.step("最後まで進み、結果が出る", async () => {
      await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
      await expect(panel(page).locator("[data-live-result]")).toContainText("2026-12-16");
    });
    await test.step("偽アプリに入力され、台本のとおりクリックされた", async () => {
      expect((await host.desktop.app()).document).toBe("2026-12-16");
      expect(await clicksAndText()).toContain("Click");
    });
    await test.step("印が、モデルが指した座標に出た（物理座標。タスクの終了で消える）", async () => {
      const marks = await live.marks();
      expect(marks.calls).toBeGreaterThan(0);
      expect(marks.shown).toBe(false); // 終了で消えた
    });
  });

  test("実行中は印が、指した座標のまま画面に出ている", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "ここを押して");
    await waitForBlocked();
    const marks = await live.marks();
    expect(marks.shown).toBe(true);
    expect(marks.marks).toEqual([{ kind: "circle", x: CLICK.x, y: CLICK.y, text: "ここ" }]);
    await expect(panel(page).locator("[data-live-marks]")).toHaveText("1");
    await live.release();
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
  });

  test("途中で口を挟むと、次の操作の前に方向を変える（応答は捨てられ、残りの操作は実行されない）", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "メモ帳に日付を書いて");
    await waitForBlocked();
    await say(page, "やっぱり右のやつ");
    await expect(panel(page).locator("[data-live-heard] li")).toHaveCount(2);
    await live.release(); // 待っていた応答（クリック）は、オーナーが話したあとなので捨てられる
    await expect(panel(page).locator("[data-live-result]")).toContainText("やっぱり右のやつ");
    expect(await clicksAndText()).toEqual([]);
    expect((await live.model()).owner_notes).toEqual(["やっぱり右のやつ"]);
  });

  test("「止めて」と打つと、次の操作の前に止まる（モデルには渡さず、決め打ちで中断）", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "メモ帳に日付を書いて");
    await waitForBlocked();
    await say(page, "止めて");
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
    await expect(panel(page)).toContainText("中断");
    await live.release();
    expect(await clicksAndText()).toEqual([]);
    expect((await host.desktop.app()).document).toBe("");
  });

  test("停止ボタンはひと操作で止まる", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "メモ帳に日付を書いて");
    await waitForBlocked();
    await page.locator("[data-live-stop]").click();
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
    await expect(panel(page)).toContainText("中断");
    await live.release();
    expect(await clicksAndText()).toEqual([]);
  });

  test("キルスイッチで即止まる。解除後は次の操作が実行されない", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "メモ帳に日付を書いて");
    await waitForBlocked();
    await host.triggerKillSwitch();
    // キルスイッチ中はリモートの全リクエストが 503（画面は更新できない）。ホスト側で、リースが即外れ、タスクの次の操作が走らないことを見る。
    await expect.poll(async () => (await host.lease()).held).toBe(false);
    await live.release();
    expect(await clicksAndText()).toEqual([]);
    await host.releaseKillSwitch();
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
    await expect(panel(page)).toContainText("中断");
    expect(await clicksAndText()).toEqual([]);
  });

  test("取り返しのつかない操作の前は、ホストの承認で止まる（許可すると進み、拒否すると終わる）", async ({ page }) => {
    await live.script("confirm");
    await page.goto("/live");
    await startByText(page, "山田さんにメッセージを送って");

    await test.step("承認が出るまで、何も操作されない", async () => {
      await expect.poll(async () => (await live.approvals()).length).toBe(1);
      const [req] = await live.approvals();
      expect(req.kind).toBe("judge_action");
      expect(req.detail).toContain("メッセージを送信する");
      expect(await clicksAndText()).toEqual([]);
    });
    await test.step("許可すると、台本の続き（印・クリック・入力）が実行される", async () => {
      await live.resolveApproval(true);
      await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
      await expect(panel(page).locator("[data-live-result]")).toBeVisible();
      expect(await clicksAndText()).toContain("Click");
    });

    await test.step("拒否すると、タスクが終わり、何も操作されない", async () => {
      await host.reset();
      await host.identify("registered");
      await live.script("confirm");
      await page.goto("/live");
      await startByText(page, "山田さんにメッセージを送って");
      await expect.poll(async () => (await live.approvals()).length).toBe(1);
      await live.resolveApproval(false);
      await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
      await expect(panel(page).locator('[data-live-error="approval_denied"]')).toBeVisible();
      expect(await clicksAndText()).toEqual([]);
    });
  });

  test("教えるだけのモード: 印は出すが、入力は一切実行しない", async ({ page }) => {
    await live.script("block");
    await page.goto("/live");
    await startByText(page, "保存ボタンはどこ？", "guide");
    await waitForBlocked();
    expect((await live.marks()).shown).toBe(true);
    await live.release(); // 台本は 2 手目でクリック（入力）を返す。教えるだけのモードでは実行されず、失敗で終わる
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
    await expect(panel(page).locator("[data-live-error]")).toBeVisible();
    expect(await clicksAndText()).toEqual([]);
    expect((await host.desktop.app()).document).toBe("");
  });
});

test.describe("ホストの画面（声と文字）", () => {
  test("同意 → マイク → 話している途中の文字から動き出し、確定した発話で方向を変える", async ({ page }) => {
    await live.script("block");
    await live.setTranscript("メモ帳を開いて今日の日付を書いて");
    await page.goto(`${guiURL}/live`);

    await test.step("Permissions-Policy: ホストの画面だけマイクが使える", async () => {
      const allowed = await microphoneAllowed(page);
      expect(allowed).toBe(true);
    });

    const card = page.locator("#live-voice-card");
    await test.step("同意するまで、マイクは出ない。同意すると出る", async () => {
      await expect(card).toHaveAttribute("data-voice-consent", "false");
      await expect(card.locator('[data-voice-reason="voice_consent_missing"]')).toBeVisible();
      await expect(page.locator("remo-live-voice")).toHaveCount(0);
      await card.getByRole("checkbox").check();
      await expect(card).toHaveAttribute("data-voice-consent", "true");
      await expect(card.locator("[data-voice-consent-at]")).toBeVisible();
      await expect(page.locator("remo-live-voice")).toHaveCount(1);
    });

    await test.step("マイクを入れると、途中の文字が出て、そこからタスクが始まる", async () => {
      await page.locator("remo-live-voice [data-voice-toggle]").click();
      await expect(page.locator("remo-live-voice [data-voice-partial]")).toBeVisible();
      await expect(controls(page)).toHaveAttribute("data-live-active", "true");
      await waitForBlocked();
    });

    await test.step("話し終えると（確定）、途中の文字は確定した発話に移る", async () => {
      await live.finishUtterance();
    });

    await test.step("確定した発話が、実行中のタスクへ指示として届く", async () => {
      await expect(page.locator("remo-live-voice [data-voice-heard] li")).toHaveCount(1);
      await expect(panel(page).locator("[data-live-heard] li")).toHaveCount(2);
      await expect(panel(page).locator("[data-live-heard] li").last()).toContainText("メモ帳を開いて今日の日付を書いて");
    });

    await test.step("待っていた応答（クリック）は捨てられ、モデルは口を挟んだ文を読んで答える", async () => {
      await live.release();
      await expect(panel(page).locator("[data-live-result]")).toContainText("メモ帳を開いて今日の日付を書いて");
      expect(await clicksAndText()).toEqual([]);
    });

    await test.step("偽の Realtime には、音声と Bearer が届いた（キーの値は見ない）", async () => {
      const rt = await live.realtime();
      expect(rt.connections).toBe(1);
      expect(rt.bearer).toBe(true);
      expect(rt.session_updated).toBe(true);
      expect(rt.audio_bytes).toBeGreaterThan(0);
    });

    await test.step("マイクを切ると、声のセッションが終わる", async () => {
      await page.locator("remo-live-voice [data-voice-toggle]").click();
      // 止めている間（stopping）を経て、声の入力が待機（idle）に戻る。「聞いている」でなくなっただけでは、止め損ねた別の状態を見逃す。
      await expect(page.locator("remo-live-voice [data-voice-status]")).toHaveAttribute("data-voice-status", "idle");
    });
  });

  test("声で「止めて」と言うと、次の操作の前に止まる", async ({ page }) => {
    await live.script("block");
    await page.goto(`${guiURL}/live`);
    await page.locator("#live-voice-card").getByRole("checkbox").check();
    await expect(page.locator("remo-live-voice")).toHaveCount(1);
    await startByText(page, "メモ帳に日付を書いて");
    await waitForBlocked();
    await live.setTranscript("止めて");
    await page.locator("remo-live-voice [data-voice-toggle]").click();
    await expect(page.locator("remo-live-voice [data-voice-partial]")).toBeVisible();
    await live.finishUtterance();
    await expect(panel(page)).toHaveAttribute("data-live-state", "ended");
    await expect(panel(page)).toContainText("中断");
    await live.release();
    expect(await clicksAndText()).toEqual([]);
  });

  test("キルスイッチの発動中は、声を使えない理由が出る", async ({ page }) => {
    await host.triggerKillSwitch();
    await page.goto(`${guiURL}/live`);
    await page.locator("#live-voice-card").getByRole("checkbox").check();
    await expect(page.locator('#live-voice-card [data-voice-reason="kill_switch"]')).toBeVisible();
    await host.releaseKillSwitch();
  });
});
