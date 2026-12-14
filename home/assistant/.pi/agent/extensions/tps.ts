import {
  FooterComponent,
  type ExtensionAPI,
} from "@earendil-works/pi-coding-agent";
import { truncateToWidth } from "@earendil-works/pi-tui";

const original: FooterComponent["render"] = (FooterComponent.prototype.render =
  (FooterComponent.prototype.render as any).__unpatched ??
  FooterComponent.prototype.render);

export default function tps(pi: ExtensionAPI) {
  let tps: number | undefined;

  FooterComponent.prototype.render = Object.assign(
    function (
      this: FooterComponent,
      ...args: Parameters<FooterComponent["render"]>
    ) {
      const lines = original.apply(this, args);
      if (tps !== undefined && lines.length > 1) {
        lines[1] = truncateToWidth(
          lines[1].replace("(auto)", `↯${tps.toFixed(1)}`),
          args[0],
          "",
        );
      }
      return lines;
    },
    { __unpatched: original },
  );

  pi.on("provider_stream_event", async (event: any) => {
    const value = event.data?.timings?.predicted_per_second;
    if (typeof value === "number" && Number.isFinite(value) && value > 0) {
      tps = value;
    }
  });
}
