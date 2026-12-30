import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { BotListView, CardListView } from "../../lib/muse-types";

// Keep private decisions out of the project/session inbox. Read a bounded
// first page from already connected Homes and retain only a lower bound.
export function useMuseAttention(visible: boolean) {
  const [badge, set] = useState("");
  useEffect(() => {
    let closed = false;
    let inflight = false;
    set("");
    if (!visible) return;
    async function update() {
      if (closed || inflight || document.hidden) return;
      inflight = true;
      let value = "";
      try {
        const status = await bridge.daemonStatus();
        if (closed || !status.connected) return;
        const { generation, missing } = await bridge.museAccess();
        if (closed || missing.BotList || missing.CardList) return;
        const reply = await bridge.museCall({ operation: "BotList", generation, body: {} });
        if (closed || reply.code) return;
        const homes = (reply.data as BotListView).bots.filter(bot => bot.enabled && bot.state === "ready");
        let count = 0, partial = homes.length > 4;
        for (const { botId } of homes.slice(0, 4)) {
          const r = await bridge.museCall({ operation: "CardList", generation, body: { botId, limit: 20 } });
          if (closed || r.code) return;
          const page = r.data as CardListView;
          partial ||= !!page.next;
          for (const c of page.cards) if (c.state === "pending" && c.expiresMs > Date.now()) count++;
        }
        if (count) value = `${count}${partial ? "+" : ""}`;
      } catch {
        // Disconnected or revoked: remove the old count, never invent a zero.
      } finally {
        inflight = false;
        if (!closed) set(value);
      }
    }
    void update();
    const timer = window.setInterval(update, 60000);
    window.addEventListener("focus", update);
    return () => { closed = true; window.clearInterval(timer); window.removeEventListener("focus", update); };
  }, [visible]);
  return badge;
}
