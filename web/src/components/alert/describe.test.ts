import { describe, expect, it } from "vitest";
import { deliveryError } from "./describe";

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
