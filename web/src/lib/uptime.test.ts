import { create } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import {
  UptimeBucketSchema,
  UptimeCheckSchema,
  UptimeOutcome,
  UptimeReason,
  UptimeStatus,
} from "@/gen/izci/api/v1/uptime_pb";
import {
  bucketState,
  daysLeft,
  describeReason,
  formatAvailability,
  shortAddress,
  uptimeLook,
} from "./uptime";

describe("formatAvailability", () => {
  it("never rounds an outage away", () => {
    expect(formatAvailability(1)).toBe("%100");
    expect(formatAvailability(0.99999)).toBe("%99,99");
    expect(formatAvailability(0.985)).toBe("%98,50");
    expect(formatAvailability(undefined)).toBe("—");
  });
});

describe("uptimeLook", () => {
  const look = (init: Parameters<typeof create<typeof UptimeCheckSchema>>[1]) =>
    uptimeLook(create(UptimeCheckSchema, init)).label;
  it("names the state that matters most", () => {
    expect(look({ status: UptimeStatus.UP })).toBe("Erişilebilir");
    expect(look({ status: UptimeStatus.PENDING })).toBe("İlk denetim bekleniyor");
    expect(look({ status: UptimeStatus.UP, failures: 1 })).toBe("Doğrulanıyor");
    expect(look({ status: UptimeStatus.DOWN, failures: 9 })).toBe("Erişilemiyor");
    expect(look({ status: UptimeStatus.DOWN, recoveringSince: timestampFromMs(1) })).toBe("Düzeliyor");
    expect(look({ status: UptimeStatus.UP, maintenanceUntil: timestampFromMs(1) })).toBe("Bakımda");
    expect(look({ status: UptimeStatus.UP, paused: true, maintenanceUntil: timestampFromMs(1) })).toBe(
      "Duraklatıldı",
    );
    expect(look({ status: UptimeStatus.UP, lastResult: { outcome: UptimeOutcome.UNKNOWN } })).toBe(
      "Ölçülemiyor",
    );
  });
});

describe("bucketState", () => {
  const state = (measured: number, down: number, checks: number, failed: number) =>
    bucketState(
      create(UptimeBucketSchema, {
        measured: durationFromMs(measured * 1000),
        down: durationFromMs(down * 1000),
        checks,
        failed,
      }),
    );
  it("follows the outages where time was measured", () => {
    expect(state(0, 0, 0, 0)).toBe("none");
    expect(state(3600, 0, 60, 2)).toBe("up");
    expect(state(3600, 120, 60, 4)).toBe("partial");
    expect(state(3600, 3000, 60, 50)).toBe("down");
  });
  it("follows the requests in the last hour", () => {
    expect(state(0, 0, 1, 0)).toBe("up");
    expect(state(0, 0, 1, 1)).toBe("down");
    expect(state(0, 0, 3, 1)).toBe("partial");
  });
});

describe("texts", () => {
  it("adds the status code to the reason", () => {
    expect(describeReason({ reason: UptimeReason.STATUS, statusCode: 503 })).toBe("Beklenmeyen yanıt: 503");
    expect(describeReason({ reason: UptimeReason.TIMEOUT, statusCode: 0 })).toBe("Zamanında yanıt vermedi");
    expect(describeReason({ reason: UptimeReason.UNSPECIFIED, statusCode: 200 })).toBe("");
  });
  it("shortens addresses and counts days", () => {
    expect(shortAddress("https://portal.example.com/")).toBe("portal.example.com");
    expect(shortAddress("http://portal.example.com/durum?a=1")).toBe("portal.example.com/durum?a=1");
    const check = create(UptimeCheckSchema, { certificateExpiresAt: timestampFromMs(10.5 * 86_400_000) });
    expect(daysLeft(check, 0)).toBe(10);
    expect(daysLeft(check, 11 * 86_400_000)).toBe(-1);
    expect(daysLeft(create(UptimeCheckSchema, {}))).toBeUndefined();
  });
});
