import { expect, test } from "vitest";
import { productOfInfo } from "./product";
import { readChatModeCookie, writeChatModeCookie } from "./chat/chatModeCookie";
import { fetchExtensionHostInfo } from "./extensions/hostCompatibility";

test("product identity exposes only public data and inline images", async () => {
  const info = {
    version: "1.4.0",
    product: {
      name: "Studio",
      id: "studio",
      private: "omit",
      branding: {
        logo: "https://example.com/image.svg",
        icon: "data:image/png;base64,QQ==",
      },
      defaults: { mode: "plan" },
    },
  };
  const profile = productOfInfo(info)!;
  expect(profile.branding.logo).toBe("");
  expect(profile.branding.icon).toBe(info.product.branding.icon);
  expect(profile).not.toHaveProperty("private");
  expect(
    (await fetchExtensionHostInfo(async () => Response.json(info))).product,
  ).toEqual(profile);
  expect(productOfInfo({})).toBeUndefined();
  expect(readChatModeCookie(profile.defaults.mode)).toBe("plan");
  writeChatModeCookie("ask");
  try {
    expect(readChatModeCookie("plan")).toBe("ask");
  } finally {
    document.cookie = "coddy_chat_mode=; Path=/; Max-Age=0";
  }
});
