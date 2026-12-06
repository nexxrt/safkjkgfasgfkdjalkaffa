import { describe, expect, it } from "vitest";
import { buildSfuRoomId, selectCallTopology } from "./sfu-client";

describe("sfu-client topology selection", () => {
  it("keeps 2-4 participants in P2P mesh and escalates 5+ to SFU when enabled", () => {
    expect(selectCallTopology(2, true)).toBe("p2p-mesh");
    expect(selectCallTopology(4, true)).toBe("p2p-mesh");
    expect(selectCallTopology(5, true)).toBe("sfu");
    expect(selectCallTopology(10, true)).toBe("sfu");
    expect(selectCallTopology(8, false)).toBe("p2p-mesh");
  });

  it("sanitizes SFU room identifiers safely", () => {
    expect(buildSfuRoomId("general")).toBe("room_general");
    expect(buildSfuRoomId("../bad room!")).toBe("room____bad_room_");
  });
});
