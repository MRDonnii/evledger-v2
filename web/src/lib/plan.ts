import type { VehicleView } from "../api/client";

/** Planen vises kun, når det er den, der styrer bilen: ikke ved stop, Styr selv, gæst eller en bil, der ikke er valgt på ladeboksen. */
export function planHidden(view: VehicleView, guestActive: boolean): boolean {
  const code = view.status?.code ?? "";
  const lit = view.status?.button ?? "";
  return (
    guestActive ||
    lit === "stop" ||
    lit === "manual" ||
    code === "disabled" ||
    code === "idle" ||
    code === "no_vehicle" ||
    code.startsWith("guest_")
  );
}
