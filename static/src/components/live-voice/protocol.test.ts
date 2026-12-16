import { expect } from "@open-wc/testing";
import { parseStartedId, parseVoiceSnapshot, problemDetailOf } from "./protocol";

const valid = { seq: 3, state: "speaking", partial: "メモ帳を", heard: ["こんにちは"], task_id: "T1", error: "", error_message: "" };

describe("parseVoiceSnapshot", () => {
  it("reads the server's snapshot", () => {
    expect(parseVoiceSnapshot(valid)).to.deep.equal({
      seq: 3, state: "speaking", partial: "メモ帳を", heard: ["こんにちは"], taskId: "T1", error: "", errorMessage: "",
    });
  });

  it("rejects shapes that are not a snapshot", () => {
    for (const bad of [null, "x", 1, {}, { ...valid, state: "weird" }, { ...valid, seq: "3" }, { ...valid, heard: [1] }, { ...valid, heard: "a" }, { ...valid, partial: null }]) {
      expect(parseVoiceSnapshot(bad), JSON.stringify(bad)).to.equal(null);
    }
  });

  it("tolerates missing optional fields", () => {
    expect(parseVoiceSnapshot({ seq: 0, state: "closed", partial: "", heard: [] })).to.deep.equal({
      seq: 0, state: "closed", partial: "", heard: [], taskId: "", error: "", errorMessage: "",
    });
  });
});

describe("parseStartedId / problemDetailOf", () => {
  it("reads the session id and the problem detail only when they are non-empty strings", () => {
    expect(parseStartedId({ id: "v1" })).to.equal("v1");
    expect(parseStartedId({ id: "" })).to.equal(null);
    expect(parseStartedId({ id: 3 })).to.equal(null);
    expect(parseStartedId(null)).to.equal(null);
    expect(problemDetailOf({ detail: "キーを登録してください" }, "fb")).to.equal("キーを登録してください");
    expect(problemDetailOf({ detail: "" }, "fb")).to.equal("fb");
    expect(problemDetailOf(undefined, "fb")).to.equal("fb");
  });
});
