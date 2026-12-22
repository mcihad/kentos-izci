import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { AlertRuleSchema, ChannelSchema, TriggerKind } from "@/gen/izci/api/v1/alert_pb";
import { ProjectRefSchema } from "@/gen/izci/api/v1/common_pb";
import { deliveryError, describeRule } from "./describe";

describe("describeRule", () => {
  const channels = [create(ChannelSchema, { id: "1", name: "Genel" })];
  it("describes usage rules without the filters of issues", () => {
    const rule = create(AlertRuleSchema, { trigger: { kind: TriggerKind.USAGE }, channelIds: ["1"] });
    expect(describeRule(rule, channels)).toBe(
      "Olay kotası dolarken ya da bir proje olay kaybettiğinde Genel kanalına bildirir.",
    );
    rule.project = create(ProjectRefSchema, { id: "2", slug: "kalem", name: "Kalem" });
    expect(describeRule(rule, channels)).toBe("Kalem projesi olay kaybettiğinde Genel kanalına bildirir.");
  });
  it("describes issue rules", () => {
    const rule = create(AlertRuleSchema, {
      trigger: { kind: TriggerKind.REGRESSION },
      filters: { environments: ["production"] },
      channelIds: ["1"],
    });
    expect(describeRule(rule, channels)).toBe(
      "Tüm projelerde production ortamında çözülmüş bir hata geri döndüğünde Genel kanalına bildirir.",
    );
  });
});

describe("deliveryError", () => {
  it("says the known reasons in Turkish", () => {
    expect(
      deliveryError("the destination resolves to …; set NOTIFY_ALLOW_PRIVATE_NETWORKS=true to allow it"),
    ).toMatch(/özel bir ağda/);
    expect(deliveryError("POST kanca.ornek.test: dial tcp: lookup kanca.ornek.test: no such host")).toMatch(
      /Adres bulunamadı/,
    );
    expect(deliveryError("kanca.ornek.test answered 503")).toBe("kanca.ornek.test 503 yanıtını verdi.");
    expect(deliveryError("kanca.ornek.test answered 400: bad payload")).toBe(
      "kanca.ornek.test 400 yanıtını verdi: bad payload",
    );
  });
  it("keeps an unknown reason as it came", () => {
    expect(deliveryError("SMTP: 535 authentication failed")).toBe("SMTP: 535 authentication failed");
  });
});
