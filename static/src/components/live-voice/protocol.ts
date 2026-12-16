// ライブ操作の声のルート（internal/web/handler/gui/live.go）の応答の読み取り。サーバーが返す JSON を、型の検査を通してから使う。

export type VoiceState = "listening" | "speaking" | "closed";

// GET {start-url}/{id} の応答（voiceSnapshot）。
export interface VoiceSnapshot {
  seq: number;
  state: VoiceState;
  partial: string;
  heard: string[];
  taskId: string;
  error: string;
  errorMessage: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

// parseVoiceSnapshot は poll の応答を読む。形が違えば null（呼び出し側は失敗として数える）。
export function parseVoiceSnapshot(value: unknown): VoiceSnapshot | null {
  if (!isRecord(value)) {
    return null;
  }
  const { seq, state, partial, heard, task_id: taskId, error, error_message: errorMessage } = value;
  if (typeof seq !== "number" || (state !== "listening" && state !== "speaking" && state !== "closed")) {
    return null;
  }
  if (typeof partial !== "string" || !Array.isArray(heard) || !heard.every((line) => typeof line === "string")) {
    return null;
  }
  return {
    seq,
    state,
    partial,
    heard,
    taskId: typeof taskId === "string" ? taskId : "",
    error: typeof error === "string" ? error : "",
    errorMessage: typeof errorMessage === "string" ? errorMessage : "",
  };
}

// parseStartedId は POST {start-url} の応答 {"id": …} から id を取り出す。
export function parseStartedId(value: unknown): string | null {
  return isRecord(value) && typeof value.id === "string" && value.id !== "" ? value.id : null;
}

// problemDetailOf は problem+json の detail（利用者向けの固定文）。無ければ fallback。
export function problemDetailOf(value: unknown, fallback: string): string {
  return isRecord(value) && typeof value.detail === "string" && value.detail !== "" ? value.detail : fallback;
}
