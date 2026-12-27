import { useEffect, useState } from "react";
import {
  AlertTriangle,
  Car,
  Check,
  CheckCircle2,
  Info,
  Loader2,
  Pencil,
  PlugZap,
  Plus,
  Power,
  Radio,
  RefreshCw,
  RotateCcw,
  Sliders,
  Trash2,
  Upload,
  Users,
  X,
} from "lucide-react";
import {
  api,
  type ChargeMode,
  type ChargerConfig,
  type Circuit,
  type DashboardState,
  type User,
  type Vehicle,
} from "../api/client";
import { GuestChargeModal } from "../components/GuestChargeModal";
import { ModalSheet } from "../components/ModalSheet";
import { fmtKw, fmtKwh } from "../lib/format";

interface Props {
  state: DashboardState;
  user: User;
  onSelectVehicle: (id: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
  onRefresh: () => void;
}

const INPUT_CLS =
  "w-full px-3.5 py-2.5 rounded-xl bg-[var(--surface-2)] border border-[var(--line)] text-sm min-h-[42px]";

export function DevicesPage({ state, user, onSelectVehicle, onToast, onRefresh }: Props) {
  const isAdmin = user.role === "admin";
  const isWriter = isAdmin || user.role === "family";

  const [circuits, setCircuits] = useState<Circuit[]>([]);
  const [editVehicle, setEditVehicle] = useState<Vehicle | null>(null);
  const [addVehicleOpen, setAddVehicleOpen] = useState(false);
  const [editCharger, setEditCharger] = useState<ChargerConfig | null>(null);
  const [addChargerOpen, setAddChargerOpen] = useState(false);
  const [guestChargerId, setGuestChargerId] = useState<string | null>(null);
  const [zaptecId, setZaptecId] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [cmdDone, setCmdDone] = useState<Record<string, "ok" | "err">>({});

  useEffect(() => {
    api.circuits().then(setCircuits).catch(() => {});
  }, []);

  const runZaptec = async (id: string, cmd: string, label: string, value?: number) => {
    const key = `${id}:${cmd}:${value ?? ""}`;
    setBusyId(key);
    try {
      const res = await api.zaptecCommand(id, cmd, value);
      setCmdDone((prev) => ({ ...prev, [key]: "ok" }));
      setTimeout(() => setCmdDone((prev) => {
        const next = { ...prev };
        delete next[key];
        return next;
      }), 2400);
      onToast(res.message || label);
      onRefresh();
    } catch (e) {
      setCmdDone((prev) => ({ ...prev, [key]: "err" }));
      setTimeout(() => setCmdDone((prev) => {
        const next = { ...prev };
        delete next[key];
        return next;
      }), 3000);
      onToast((e as Error).message, true);
    } finally {
      setBusyId(null);
    }
  };

  const renderZaptecBtn = (
    chargerId: string,
    cmd: string,
    label: string,
    toastLabel: string,
    cls: string,
    value?: number,
    icon?: React.ReactNode,
    confirmMsg?: string,
  ) => {
    const key = `${chargerId}:${cmd}:${value ?? ""}`;
    const isBusy = busyId === key;
    const result = cmdDone[key];
    return (
      <button
        type="button"
        disabled={busyId !== null}
        onClick={() => {
          if (confirmMsg && !window.confirm(confirmMsg)) return;
          void runZaptec(chargerId, cmd, toastLabel, value);
        }}
        className={`ev-press px-3 py-2 rounded-xl text-xs font-semibold min-h-[38px] inline-flex items-center gap-1.5 disabled:opacity-55 ${cls}`}
      >
        {isBusy ? (
          <Loader2 className="w-3.5 h-3.5 animate-spin" />
        ) : result === "ok" ? (
          <Check className="w-3.5 h-3.5 text-[var(--charge)]" />
        ) : result === "err" ? (
          <X className="w-3.5 h-3.5 text-[var(--danger)]" />
        ) : (
          icon
        )}
        <span>{isBusy ? "Sender…" : result === "ok" ? "Udført" : result === "err" ? "Fejlede" : label}</span>
      </button>
    );
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Biler og ladere</h1>
          <p className="text-sm text-[var(--ink-muted)]">
            Ladebokse, Zaptec-styring, OCPP-server, bilopsætning og sundhedstjek
          </p>
        </div>
        {isAdmin && (
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => setAddVehicleOpen(true)}
              className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[40px] inline-flex items-center gap-1.5"
            >
              <Plus className="w-4 h-4" /> Tilføj bil
            </button>
            <button
              type="button"
              onClick={() => setAddChargerOpen(true)}
              className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-[var(--charge)] text-white min-h-[40px] inline-flex items-center gap-1.5"
            >
              <Plus className="w-4 h-4" /> Tilføj ladeboks
            </button>
          </div>
        )}
      </div>

      {/* Ladebokse */}
      <section className="space-y-3">
        <h2 className="text-base font-semibold">Ladebokse</h2>
        {state.chargers.length === 0 ? (
          <div className="ev-panel p-6 text-center text-sm text-[var(--ink-muted)]">
            Ingen ladebokse opsat endnu.
          </div>
        ) : (
          state.chargers.map((cv) => {
            const ch = cv.charger;
            const tel = cv.telemetry;
            const isZaptec = ch.driver.toLowerCase() === "zaptec";
            return (
              <div key={ch.id} className="ev-panel p-4 sm:p-5 space-y-3">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="flex items-center gap-3">
                    <div
                      className="w-10 h-10 rounded-xl flex items-center justify-center shrink-0"
                      style={{
                        background: tel.online ? "var(--charge-soft)" : "var(--danger-soft)",
                        color: tel.online ? "var(--charge)" : "var(--danger)",
                      }}
                    >
                      <PlugZap className="w-5 h-5" />
                    </div>
                    <div>
                      <div className="font-semibold flex items-center gap-2">
                        <span>{ch.name}</span>
                        {!ch.enabled && (
                          <span className="text-[11px] px-2 py-0.5 rounded-full bg-[var(--surface-2)] text-[var(--ink-muted)]">
                            Deaktiveret
                          </span>
                        )}
                      </div>
                      <div className="text-xs text-[var(--ink-muted)]">
                        {ch.driver.toUpperCase()} · {tel.active_phases} faser · {Math.round(ch.min_current)}–
                        {Math.round(ch.max_current)} A · sikring {Math.round(ch.main_fuse_a)} A
                        {cv.active_vehicle_name ? ` · ${cv.active_vehicle_name}` : ""}
                      </div>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <span
                      className="text-xs font-semibold px-2.5 py-1 rounded-full"
                      style={{
                        background: tel.online ? "var(--charge-soft)" : "var(--danger-soft)",
                        color: tel.online ? "var(--charge)" : "var(--danger)",
                      }}
                    >
                      {tel.online ? "Online" : "Offline"}
                    </span>
                    {state.guest?.active && state.guest.charger_id === ch.id ? (
                      <span className="inline-flex items-center gap-1.5 text-xs font-semibold px-2.5 py-1 rounded-full bg-[var(--charge-soft)] text-[var(--charge)]">
                        <span className="w-1.5 h-1.5 rounded-full bg-[var(--charge)] animate-pulse" />
                        Gæst: {state.guest.guest_name || "Aktiv"}
                      </span>
                    ) : (
                      isWriter &&
                      !state.guest?.active && (
                        <button
                          type="button"
                          onClick={() => setGuestChargerId(ch.id)}
                          className="ev-press px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--charge-soft)] text-[var(--charge)] border border-[var(--charge)]/40 min-h-[34px] inline-flex items-center gap-1"
                        >
                          <Users className="w-3.5 h-3.5" /> Gæst
                        </button>
                      )
                    )}
                    {isWriter && isZaptec && (
                      <button
                        type="button"
                        onClick={() => setZaptecId(zaptecId === ch.id ? null : ch.id)}
                        className="px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[34px] inline-flex items-center gap-1"
                      >
                        <Sliders className="w-3.5 h-3.5" /> Zaptec
                      </button>
                    )}
                    {isWriter && (
                      <button
                        type="button"
                        onClick={() => setEditCharger(ch)}
                        className="px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[34px] inline-flex items-center gap-1"
                      >
                        <Pencil className="w-3.5 h-3.5" /> Redigér
                      </button>
                    )}
                  </div>
                </div>

                <div className="grid grid-cols-3 gap-2">
                  <div className="ev-subpanel p-2.5">
                    <div className="text-[11px] text-[var(--ink-muted)]">Effekt</div>
                    <div className="text-sm font-bold tabular">{fmtKw(tel.power_w / 1000)}</div>
                  </div>
                  <div className="ev-subpanel p-2.5">
                    <div className="text-[11px] text-[var(--ink-muted)]">Strøm</div>
                    <div className="text-sm font-bold tabular">{tel.current_a.toFixed(1).replace(".", ",")} A</div>
                  </div>
                  <div className="ev-subpanel p-2.5">
                    <div className="text-[11px] text-[var(--ink-muted)]">Session</div>
                    <div className="text-sm font-bold tabular">{fmtKwh(tel.energy_kwh)}</div>
                  </div>
                </div>

                {cv.status_explain && <p className="text-xs text-[var(--ink-muted)]">{cv.status_explain}</p>}

                {/* Zaptec værktøjspanelet */}
                {isWriter && isZaptec && zaptecId === ch.id && (
                  <div className="ev-subpanel p-3.5 space-y-2.5">
                    <div className="text-xs font-semibold text-[var(--ink-muted)]">Zaptec direkte styring</div>
                    <div className="flex flex-wrap gap-2">
                      {renderZaptecBtn(ch.id, "resume", "Start / Genoptag", "Genoptager ladning", "bg-[var(--charge-soft)] text-[var(--charge)]")}
                      {renderZaptecBtn(ch.id, "stop", "Stop / Pause", "Stopper ladning", "bg-[var(--warn-soft)] text-[var(--warn)]")}
                      {renderZaptecBtn(ch.id, "authorize", "Autorisér", "Autoriserer boks", "bg-[var(--surface)] border border-[var(--line)]")}
                      {renderZaptecBtn(ch.id, "deauthorize", "Afslut session", "Afslutter session", "bg-[var(--surface)] border border-[var(--line)]")}
                      {renderZaptecBtn(ch.id, "set_phases", "1 fase", "Skifter til 1 fase", "bg-[var(--surface)] border border-[var(--line)]", 1)}
                      {renderZaptecBtn(ch.id, "set_phases", "3 faser", "Skifter til 3 faser", "bg-[var(--surface)] border border-[var(--line)]", 3)}
                      {renderZaptecBtn(
                        ch.id,
                        "restart",
                        "Genstart boks",
                        "Genstarter Zaptec-boks",
                        "bg-[var(--danger-soft)] text-[var(--danger)]",
                        undefined,
                        <RotateCcw className="w-3.5 h-3.5" />,
                        `Genstart ${ch.name}?`,
                      )}
                    </div>
                  </div>
                )}
              </div>
            );
          })
        )}
      </section>

      {/* OCPP 1.6J / 2.0.1 Server-status */}
      <section className="ev-panel p-4 sm:p-5 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <div className="w-10 h-10 rounded-xl bg-[var(--drive-soft)] text-[var(--drive)] flex items-center justify-center">
            <Radio className="w-5 h-5" />
          </div>
          <div>
            <div className="font-semibold text-sm">Indbygget OCPP 1.6J & 2.0.1-server</div>
            <div className="text-xs text-[var(--ink-muted)] tabular">
              Port {state.ocpp_port} · {state.ocpp_connected.length} tilsluttede ladebokse (klar til lokal go-e / KEBA / Alfen)
            </div>
          </div>
        </div>
        <span className="text-xs font-mono px-2.5 py-1 rounded-lg bg-[var(--surface-2)] text-[var(--ink-muted)]">
          ws://&lt;server&gt;:{state.ocpp_port}/ocpp/&lt;id&gt;
        </span>
      </section>

      {/* Biler */}
      <section className="space-y-2.5">
        <h2 className="text-base font-semibold">Biler</h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          {state.vehicles.map((vv) => {
            const v = vv.vehicle;
            return (
              <div key={v.id} className="ev-panel p-4 space-y-3">
                <div className="flex items-start justify-between gap-3">
                  <button
                    type="button"
                    onClick={() => onSelectVehicle(v.id)}
                    className="text-left min-w-0 flex-1"
                  >
                    <div className="font-semibold flex items-center gap-2">
                      <Car className="w-4 h-4 text-[var(--drive)] shrink-0" />
                      <span className="truncate">{v.name}</span>
                    </div>
                    <div className="text-xs text-[var(--ink-muted)] mt-0.5">
                      {v.model_name || v.model_key} ({v.chemistry.toUpperCase()}) · {v.capacity_kwh} kWh · {vv.activity.label}
                    </div>
                    <div className="text-[11px] text-[var(--ink-faint)] mt-1 tabular">
                      Mål {Math.round(vv.effective_target_soc)}% · Klar {v.ready_by} · Prisloft {v.price_cap.toFixed(2).replace(".", ",")} kr ·{" "}
                      {fmtKw(vv.plan_power_kw)}
                      {vv.plan_power_learned ? " (lært)" : ""}
                    </div>
                  </button>
                  <div className="text-2xl font-bold tabular text-[var(--charge)] shrink-0">
                    {v.soc != null ? `${Math.round(v.soc)}%` : "–"}
                  </div>
                </div>

                {isWriter && (
                  <div className="flex flex-wrap gap-2 pt-2 border-t border-[var(--line)]">
                    <button
                      type="button"
                      onClick={() => setEditVehicle(v)}
                      className="px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px] inline-flex items-center gap-1.5"
                    >
                      <Pencil className="w-3.5 h-3.5" /> Indstillinger
                    </button>
                    <button
                      type="button"
                      disabled={busyId === `sync:${v.id}`}
                      onClick={async () => {
                        setBusyId(`sync:${v.id}`);
                        try {
                          await api.syncVehicle(v.id, false);
                          onToast(`Synkroniserer ${v.name}`);
                          onRefresh();
                        } catch (e) {
                          onToast((e as Error).message, true);
                        } finally {
                          setBusyId(null);
                        }
                      }}
                      className="px-3 py-1.5 rounded-xl text-xs font-semibold bg-[var(--surface-2)] border border-[var(--line)] min-h-[36px] inline-flex items-center gap-1.5"
                    >
                      <RefreshCw className="w-3.5 h-3.5" /> Opdatér nu
                    </button>
                    <button
                      type="button"
                      onClick={() => onSelectVehicle(v.id)}
                      className="ml-auto px-3 py-1.5 rounded-xl text-xs font-semibold text-[var(--drive)] bg-[var(--drive-soft)] min-h-[36px]"
                    >
                      Åbn overblik
                    </button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </section>

      {/* Sundhedstjek */}
      <section className="space-y-2.5">
        <h2 className="text-base font-semibold">Sundhedstjek</h2>
        {state.checks.length === 0 ? (
          <div className="ev-panel p-4 flex items-center gap-2.5 text-sm">
            <CheckCircle2 className="w-5 h-5 text-[var(--charge)]" />
            <span>Alt kører uden bemærkninger.</span>
          </div>
        ) : (
          state.checks.map((c) => {
            const Icon = c.severity === "error" || c.severity === "warning" ? AlertTriangle : Info;
            const col = c.severity === "error" ? "var(--danger)" : c.severity === "warning" ? "var(--warn)" : "var(--drive)";
            return (
              <div key={c.id} className="ev-panel p-4 flex items-start gap-3">
                <Icon className="w-5 h-5 shrink-0 mt-0.5" style={{ color: col }} />
                <div>
                  <div className="font-semibold text-sm">{c.title}</div>
                  <p className="text-xs text-[var(--ink-muted)] mt-0.5 leading-relaxed">{c.detail}</p>
                </div>
              </div>
            );
          })
        )}
      </section>

      {/* Modals */}
      <GuestChargeModal
        open={guestChargerId !== null}
        chargers={state.chargers}
        initialChargerId={guestChargerId ?? undefined}
        priceNow={state.price_now}
        currency={state.currency}
        onClose={() => setGuestChargerId(null)}
        onStarted={(msg) => {
          onToast(msg);
          onRefresh();
        }}
        onError={(msg) => onToast(msg, true)}
      />

      {editVehicle && (
        <VehicleEditModal
          vehicle={editVehicle}
          isAdmin={isAdmin}
          onClose={() => setEditVehicle(null)}
          onSaved={() => {
            setEditVehicle(null);
            onRefresh();
          }}
          onToast={onToast}
        />
      )}

      {addVehicleOpen && (
        <AddVehicleModal
          onClose={() => setAddVehicleOpen(false)}
          onCreated={() => {
            setAddVehicleOpen(false);
            onRefresh();
          }}
          onToast={onToast}
        />
      )}

      {editCharger && (
        <ChargerEditModal
          charger={editCharger}
          vehicles={state.vehicles.map((v) => v.vehicle)}
          circuits={circuits}
          isAdmin={isAdmin}
          onClose={() => setEditCharger(null)}
          onSaved={() => {
            setEditCharger(null);
            onRefresh();
          }}
          onToast={onToast}
        />
      )}

      {addChargerOpen && (
        <AddChargerModal
          vehicles={state.vehicles.map((v) => v.vehicle)}
          circuits={circuits}
          onClose={() => setAddChargerOpen(false)}
          onCreated={() => {
            setAddChargerOpen(false);
            onRefresh();
          }}
          onToast={onToast}
        />
      )}
    </div>
  );
}

function parseJSON<T>(raw: string | undefined, fallback: T): T {
  if (!raw) return fallback;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

function VehicleEditModal({
  vehicle,
  isAdmin,
  onClose,
  onSaved,
  onToast,
}: {
  vehicle: Vehicle;
  isAdmin: boolean;
  onClose: () => void;
  onSaved: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const haInit = parseJSON<Record<string, string>>(vehicle.ha_config_json, {});
  const [name, setName] = useState(vehicle.name);
  const [modelName, setModelName] = useState(vehicle.model_name || "");
  const [modelKey, setModelKey] = useState(vehicle.model_key || "");
  const [capacity, setCapacity] = useState(String(vehicle.capacity_kwh));
  const [chemistry, setChemistry] = useState(vehicle.chemistry || "nmc");
  const [lfpDays, setLfpDays] = useState(String(vehicle.lfp_calibration_days ?? 14));
  const [chargeMode, setChargeMode] = useState<ChargeMode>(vehicle.charge_mode);
  const [defaultMode, setDefaultMode] = useState(vehicle.default_charge_mode || "");
  const [planStrategy, setPlanStrategy] = useState(vehicle.plan_strategy || "daily");
  const [targetSoc, setTargetSoc] = useState(String(Math.round(vehicle.target_soc)));
  const [minSoc, setMinSoc] = useState(String(Math.round(vehicle.min_soc)));
  const [readyBy, setReadyBy] = useState(vehicle.ready_by || "07:00");
  const [priceCap, setPriceCap] = useState(String(vehicle.price_cap ?? 2.0));
  const [cheapLimit, setCheapLimit] = useState(vehicle.cheap_price_limit != null ? String(vehicle.cheap_price_limit) : "");
  const [bonusSoc, setBonusSoc] = useState(String(Math.round(vehicle.bonus_soc || 90)));
  const [priority, setPriority] = useState(String(vehicle.priority || 1));
  const [rfid, setRfid] = useState(vehicle.rfid_tag || "");
  const [vin, setVin] = useState(vehicle.vin || "");
  const [apiDriver, setApiDriver] = useState(vehicle.api_driver || "manual");
  const [socEntity, setSocEntity] = useState(haInit.soc_entity || "");
  const [rangeEntity, setRangeEntity] = useState(haInit.range_entity || "");
  const [pluggedEntity, setPluggedEntity] = useState(haInit.plugged_entity || "");
  const [chargingEntity, setChargingEntity] = useState(haInit.charging_entity || "");
  const [nMorn, setNMorn] = useState(vehicle.notify_morning_receipt !== false);
  const [nEve, setNEve] = useState(vehicle.notify_evening_warning !== false);
  const [nCheap, setNCheap] = useState(vehicle.notify_cheap_fill !== false);
  const [saving, setSaving] = useState(false);

  const save = async () => {
    setSaving(true);
    try {
      const haCfg: Record<string, string> = {};
      if (socEntity.trim()) haCfg.soc_entity = socEntity.trim();
      if (rangeEntity.trim()) haCfg.range_entity = rangeEntity.trim();
      if (pluggedEntity.trim()) haCfg.plugged_entity = pluggedEntity.trim();
      if (chargingEntity.trim()) haCfg.charging_entity = chargingEntity.trim();

      const body: Record<string, unknown> = {
        name: name.trim(),
        model_name: modelName.trim(),
        model_key: modelKey.trim(),
        capacity_kwh: Number(capacity) || 60,
        chemistry,
        lfp_calibration_days: Number(lfpDays) || 0,
        charge_mode: chargeMode,
        default_charge_mode: defaultMode,
        plan_strategy: planStrategy,
        target_soc: Number(targetSoc) || 80,
        min_soc: Number(minSoc) || 20,
        ready_by: readyBy,
        price_cap: Number(priceCap) || 2.0,
        bonus_soc: Number(bonusSoc) || 90,
        priority: Number(priority) || 1,
        rfid_tag: rfid.trim(),
        vin: vin.trim(),
        api_driver: apiDriver,
        ha_config: haCfg,
        notify_morning_receipt: nMorn,
        notify_evening_warning: nEve,
        notify_cheap_fill: nCheap,
      };
      if (cheapLimit.trim() === "") {
        body.clear_cheap_price_limit = true;
      } else {
        body.cheap_price_limit = Number(cheapLimit.replace(",", "."));
      }

      await api.patchVehicle(vehicle.id, body);
      onToast(`${name} opdateret`);
      onSaved();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalSheet open title={`Indstillinger · ${vehicle.name}`} onClose={onClose}>
      <div className="space-y-4 max-h-[75dvh] overflow-y-auto pr-1">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="Bilnavn">
            <input className={INPUT_CLS} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Modelnavn">
            <input className={INPUT_CLS} value={modelName} onChange={(e) => setModelName(e.target.value)} />
          </Field>
          <Field label="Model-nøgle (fx tesla_model_3_rwd)">
            <input className={INPUT_CLS} value={modelKey} onChange={(e) => setModelKey(e.target.value)} />
          </Field>
          <Field label="Batterikapacitet (kWh)">
            <input className={INPUT_CLS} type="number" step="0.5" value={capacity} onChange={(e) => setCapacity(e.target.value)} />
          </Field>
          <Field label="Batterikemi">
            <select className={INPUT_CLS} value={chemistry} onChange={(e) => setChemistry(e.target.value)}>
              <option value="lfp">LFP (tåler 100 %)</option>
              <option value="nmc">NMC (80 % til daglig)</option>
              <option value="nca">NCA (80 % til daglig)</option>
            </select>
          </Field>
          {chemistry === "lfp" && (
            <Field label="LFP 100 %-kalibrering (dage, 0=fra)">
              <input className={INPUT_CLS} type="number" min={0} max={90} value={lfpDays} onChange={(e) => setLfpDays(e.target.value)} />
            </Field>
          )}
        </div>

        <div className="pt-2 border-t border-[var(--line)] space-y-3">
          <div className="text-xs font-semibold uppercase tracking-wide text-[var(--ink-muted)]">Ladestyring</div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="Aktiv ladetilstand">
              <select className={INPUT_CLS} value={chargeMode} onChange={(e) => setChargeMode(e.target.value as ChargeMode)}>
                <option value="smart">Smart (billigste timer)</option>
                <option value="solar_cheapest">Sol + billigst</option>
                <option value="solar">Kun solceller</option>
                <option value="price_cap">Prisloft</option>
                <option value="now">Lad nu</option>
                <option value="pause">Pause</option>
                <option value="off">Fra</option>
                <option value="manual">Manuel</option>
              </select>
            </Field>
            <Field label="Fast standardtilstand">
              <select className={INPUT_CLS} value={defaultMode} onChange={(e) => setDefaultMode(e.target.value)}>
                <option value="">Ingen (behold valgt)</option>
                <option value="smart">Smart</option>
                <option value="solar_cheapest">Sol + billigst</option>
                <option value="solar">Kun sol</option>
                <option value="price_cap">Prisloft</option>
              </select>
            </Field>
            <Field label="Lade-strategi">
              <select className={INPUT_CLS} value={planStrategy} onChange={(e) => setPlanStrategy(e.target.value)}>
                <option value="daily">Hver nat</option>
                <option value="week_safe">Uge · Tryg</option>
                <option value="week_cheapest">Uge · Billigst</option>
              </select>
            </Field>
            <Field label="Klar senest">
              <input className={INPUT_CLS} type="time" value={readyBy} onChange={(e) => setReadyBy(e.target.value)} />
            </Field>
            <Field label="Mål-SoC (%)">
              <input className={INPUT_CLS} type="number" min={20} max={100} value={targetSoc} onChange={(e) => setTargetSoc(e.target.value)} />
            </Field>
            <Field label="Nød-minimum SoC (%)">
              <input className={INPUT_CLS} type="number" min={5} max={80} value={minSoc} onChange={(e) => setMinSoc(e.target.value)} />
            </Field>
            <Field label="Prisloft (kr/kWh)">
              <input className={INPUT_CLS} type="number" step="0.05" value={priceCap} onChange={(e) => setPriceCap(e.target.value)} />
            </Field>
            <Field label="Lad altid under pris (kr, tom=fra)">
              <input className={INPUT_CLS} type="text" placeholder="fx 0.80" value={cheapLimit} onChange={(e) => setCheapLimit(e.target.value)} />
            </Field>
            <Field label="Bonus-SoC ved ekstra billig strøm (%)">
              <input className={INPUT_CLS} type="number" min={50} max={100} value={bonusSoc} onChange={(e) => setBonusSoc(e.target.value)} />
            </Field>
            <Field label="Prioritet (1 = højest)">
              <input className={INPUT_CLS} type="number" min={1} max={10} value={priority} onChange={(e) => setPriority(e.target.value)} />
            </Field>
          </div>
        </div>

        <div className="pt-2 border-t border-[var(--line)] space-y-3">
          <div className="text-xs font-semibold uppercase tracking-wide text-[var(--ink-muted)]">Bil-API, Home Assistant & ID</div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Field label="Bil-driver">
              <select className={INPUT_CLS} value={apiDriver} onChange={(e) => setApiDriver(e.target.value)}>
                <option value="tesla_owner">Tesla Owner API (gratis)</option>
                <option value="tesla_fleet">Tesla Fleet API</option>
                <option value="ha_bridge">Home Assistant</option>
                <option value="manual">Manuel</option>
              </select>
            </Field>
            <Field label="RFID-brik">
              <input className={INPUT_CLS} value={rfid} onChange={(e) => setRfid(e.target.value)} />
            </Field>
            <Field label="VIN (valgfri)">
              <input className={INPUT_CLS} value={vin} onChange={(e) => setVin(e.target.value)} />
            </Field>
            <Field label="HA batteri-sensor (soc_entity)">
              <input className={INPUT_CLS} placeholder="sensor.min_bil_battery" value={socEntity} onChange={(e) => setSocEntity(e.target.value)} />
            </Field>
            <Field label="HA rækkevidde-sensor (range_entity)">
              <input className={INPUT_CLS} placeholder="sensor.min_bil_range" value={rangeEntity} onChange={(e) => setRangeEntity(e.target.value)} />
            </Field>
            <Field label="HA tilsluttet-sensor (plugged_entity)">
              <input className={INPUT_CLS} placeholder="binary_sensor.min_bil_plugged" value={pluggedEntity} onChange={(e) => setPluggedEntity(e.target.value)} />
            </Field>
            <Field label="HA lader-sensor (charging_entity)">
              <input className={INPUT_CLS} placeholder="binary_sensor.min_bil_charging" value={chargingEntity} onChange={(e) => setChargingEntity(e.target.value)} />
            </Field>
          </div>
        </div>

        <div className="pt-2 border-t border-[var(--line)] space-y-2">
          <div className="text-xs font-semibold uppercase tracking-wide text-[var(--ink-muted)]">Beskeder for denne bil</div>
          <CheckRow label="Morgenkvittering når bilen er færdigladet" checked={nMorn} onChange={setNMorn} />
          <CheckRow label="Aftenadvarsel hvis bilen mangler kabel ved lavt batteri" checked={nEve} onChange={setNEve} />
          <CheckRow label="Forslag om billig opfyldning" checked={nCheap} onChange={setNCheap} />
        </div>

        {isAdmin && <VehicleModel3DSetting vehicleId={vehicle.id} onToast={onToast} />}

        <div className="flex flex-wrap gap-2 pt-2">
          <button
            type="button"
            disabled={saving}
            onClick={() => void save()}
            className="flex-1 py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
          >
            {saving ? "Gemmer..." : "Gem bilindstillinger"}
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={async () => {
                if (!window.confirm(`Slet bilen "${vehicle.name}"? Historiske sessioner bevares.`)) return;
                try {
                  await api.deleteVehicle(vehicle.id);
                  onToast(`${vehicle.name} slettet`);
                  onSaved();
                } catch (e) {
                  onToast((e as Error).message, true);
                }
              }}
              className="px-4 py-3 rounded-xl font-semibold text-sm text-[var(--danger)] bg-[var(--danger-soft)] min-h-[44px] inline-flex items-center gap-1.5"
            >
              <Trash2 className="w-4 h-4" /> Slet
            </button>
          )}
        </div>
      </div>
    </ModalSheet>
  );
}

function VehicleModel3DSetting({
  vehicleId,
  onToast,
}: {
  vehicleId: string;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const [exists, setExists] = useState(false);
  const [sizeMb, setSizeMb] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const load = () => {
    api
      .getVehicleModel3D(vehicleId)
      .then((info) => {
        setExists(Boolean(info.exists));
        setSizeMb(info.size ? `${(info.size / 1048576).toFixed(1).replace(".", ",")} MB` : null);
      })
      .catch(() => setExists(false));
  };

  useEffect(() => {
    load();
  }, [vehicleId]);

  const onFile = async (file?: File) => {
    if (!file) return;
    setBusy(true);
    try {
      await api.uploadVehicleModel3D(vehicleId, file);
      onToast("3D-model opdateret");
      load();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="pt-2 border-t border-[var(--line)] space-y-2">
      <div className="text-xs font-semibold uppercase tracking-wide text-[var(--ink-muted)]">3D-model (Tesla-app .glb / .zip)</div>
      <div className="ev-subpanel p-3 flex flex-wrap items-center justify-between gap-2 text-xs">
        <span className="text-[var(--ink-muted)]">
          {exists ? `Aktiv 3D-model (${sizeMb ?? "indlæst"})` : "Ingen 3D-model uploadet til denne bil"}
        </span>
        <div className="flex items-center gap-1.5">
          <label className="ev-press px-3 py-1.5 rounded-lg font-semibold bg-[var(--surface)] border border-[var(--line)] inline-flex items-center gap-1.5 cursor-pointer">
            {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Upload className="w-3.5 h-3.5" />}
            <span>{exists ? "Udskift" : "Upload .glb/.zip"}</span>
            <input
              type="file"
              accept=".glb,.zip,model/gltf-binary,application/zip"
              disabled={busy}
              className="hidden"
              onChange={(e) => void onFile(e.target.files?.[0])}
            />
          </label>
          {exists && (
            <button
              type="button"
              disabled={busy}
              onClick={async () => {
                setBusy(true);
                try {
                  await api.deleteVehicleModel3D(vehicleId);
                  onToast("3D-model fjernet");
                  load();
                } catch (e) {
                  onToast((e as Error).message, true);
                } finally {
                  setBusy(false);
                }
              }}
              className="ev-press px-2.5 py-1.5 rounded-lg font-semibold text-[var(--danger)] bg-[var(--danger-soft)] inline-flex items-center gap-1"
            >
              <Trash2 className="w-3.5 h-3.5" /> Fjern
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

function AddVehicleModal({
  onClose,
  onCreated,
  onToast,
}: {
  onClose: () => void;
  onCreated: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const [name, setName] = useState("");
  const [modelName, setModelName] = useState("Tesla Model 3 RWD");
  const [capacity, setCapacity] = useState("60");
  const [chemistry, setChemistry] = useState("lfp");
  const [driver, setDriver] = useState("manual");
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open title="Tilføj elbil" onClose={onClose}>
      <div className="space-y-3">
        <Field label="Navn">
          <input className={INPUT_CLS} placeholder="fx Min Model Y" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Model">
          <input className={INPUT_CLS} value={modelName} onChange={(e) => setModelName(e.target.value)} />
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Batteri (kWh)">
            <input className={INPUT_CLS} type="number" value={capacity} onChange={(e) => setCapacity(e.target.value)} />
          </Field>
          <Field label="Kemi">
            <select className={INPUT_CLS} value={chemistry} onChange={(e) => setChemistry(e.target.value)}>
              <option value="lfp">LFP</option>
              <option value="nmc">NMC</option>
              <option value="nca">NCA</option>
            </select>
          </Field>
        </div>
        <Field label="Driver">
          <select className={INPUT_CLS} value={driver} onChange={(e) => setDriver(e.target.value)}>
            <option value="manual">Manuel</option>
            <option value="ha_bridge">Home Assistant</option>
            <option value="tesla_owner">Tesla Owner API</option>
          </select>
        </Field>
        <button
          type="button"
          disabled={saving || !name.trim()}
          onClick={async () => {
            setSaving(true);
            try {
              await api.createVehicle({
                name: name.trim(),
                model_name: modelName.trim(),
                capacity_kwh: Number(capacity) || 60,
                chemistry,
                api_driver: driver,
              });
              onToast(`Bil "${name}" oprettet`);
              onCreated();
            } catch (e) {
              onToast((e as Error).message, true);
            } finally {
              setSaving(false);
            }
          }}
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
        >
          {saving ? "Opretter..." : "Opret bil"}
        </button>
      </div>
    </ModalSheet>
  );
}

function ChargerEditModal({
  charger,
  vehicles,
  circuits,
  isAdmin,
  onClose,
  onSaved,
  onToast,
}: {
  charger: ChargerConfig;
  vehicles: Vehicle[];
  circuits: Circuit[];
  isAdmin: boolean;
  onClose: () => void;
  onSaved: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const [name, setName] = useState(charger.name);
  const [driver, setDriver] = useState(charger.driver);
  const [maxA, setMaxA] = useState(String(charger.max_current));
  const [minA, setMinA] = useState(String(charger.min_current));
  const [phases, setPhases] = useState(String(charger.phases));
  const [phaseSwitch, setPhaseSwitch] = useState(charger.supports_phase_switch);
  const [mainFuse, setMainFuse] = useState(String(charger.main_fuse_a));
  const [activeVehicleId, setActiveVehicleId] = useState(charger.active_vehicle_id || "");
  const [circuitId, setCircuitId] = useState(charger.circuit_id || "");
  const [enabled, setEnabled] = useState(charger.enabled);
  const [zapUser, setZapUser] = useState("");
  const [zapPass, setZapPass] = useState("");
  const [zapChargerId, setZapChargerId] = useState("");
  const [goeHost, setGoeHost] = useState("");
  const [saving, setSaving] = useState(false);

  const save = async () => {
    setSaving(true);
    try {
      const cfg: Record<string, unknown> = {};
      if (zapUser.trim()) cfg.user = zapUser.trim();
      if (zapPass.trim()) cfg.password = zapPass.trim();
      if (zapChargerId.trim()) cfg.id = zapChargerId.trim();
      if (goeHost.trim()) cfg.host = goeHost.trim();

      await api.patchCharger(charger.id, {
        name: name.trim(),
        driver,
        max_current: Number(maxA) || 16,
        min_current: Number(minA) || 6,
        phases: Number(phases) || 3,
        supports_phase_switch: phaseSwitch,
        main_fuse_a: Number(mainFuse) || 25,
        active_vehicle_id: activeVehicleId,
        circuit_id: circuitId,
        enabled,
        ...(Object.keys(cfg).length > 0 ? { config: cfg } : {}),
      });
      onToast(`${name} opdateret`);
      onSaved();
    } catch (e) {
      onToast((e as Error).message, true);
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalSheet open title={`Redigér ladeboks · ${charger.name}`} onClose={onClose}>
      <div className="space-y-4 max-h-[75dvh] overflow-y-auto pr-1">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <Field label="Navn">
            <input className={INPUT_CLS} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Driver">
            <select className={INPUT_CLS} value={driver} onChange={(e) => setDriver(e.target.value)}>
              <option value="zaptec">Zaptec</option>
              <option value="ocpp">OCPP 1.6J / 2.0.1</option>
              <option value="goe">go-eCharger (lokal LAN)</option>
              <option value="ha_bridge">Home Assistant</option>
              <option value="simulator">Simulator</option>
            </select>
          </Field>
          <Field label="Maks. strøm (A)">
            <input className={INPUT_CLS} type="number" min={6} max={32} value={maxA} onChange={(e) => setMaxA(e.target.value)} />
          </Field>
          <Field label="Min. strøm (A)">
            <input className={INPUT_CLS} type="number" min={6} max={16} value={minA} onChange={(e) => setMinA(e.target.value)} />
          </Field>
          <Field label="Faser">
            <select className={INPUT_CLS} value={phases} onChange={(e) => setPhases(e.target.value)}>
              <option value="3">3 faser</option>
              <option value="1">1 fase</option>
            </select>
          </Field>
          <Field label="Hovedsikring (A)">
            <input className={INPUT_CLS} type="number" min={10} max={200} value={mainFuse} onChange={(e) => setMainFuse(e.target.value)} />
          </Field>
          <Field label="Aktiv bil på ladeboksen">
            <select className={INPUT_CLS} value={activeVehicleId} onChange={(e) => setActiveVehicleId(e.target.value)}>
              <option value="">Automatisk</option>
              {vehicles.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Sikringsgruppe">
            <select className={INPUT_CLS} value={circuitId} onChange={(e) => setCircuitId(e.target.value)}>
              <option value="">Ingen</option>
              {circuits.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name} ({c.max_current_a} A)
                </option>
              ))}
            </select>
          </Field>
        </div>

        <CheckRow label="Understøtter automatisk 1P↔3P faseskift" checked={phaseSwitch} onChange={setPhaseSwitch} />
        <CheckRow label="Ladeboks aktiveret" checked={enabled} onChange={setEnabled} />

        {driver === "zaptec" && (
          <div className="pt-2 border-t border-[var(--line)] space-y-2.5">
            <div className="text-xs font-semibold text-[var(--ink-muted)]">
              Opdatér Zaptec-login (lad felter stå tomme for at beholde gemte)
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <Field label="Zaptec e-mail">
                <input className={INPUT_CLS} placeholder="Uændret" value={zapUser} onChange={(e) => setZapUser(e.target.value)} />
              </Field>
              <Field label="Zaptec adgangskode">
                <input className={INPUT_CLS} type="password" placeholder="Uændret" value={zapPass} onChange={(e) => setZapPass(e.target.value)} />
              </Field>
              <Field label="Zaptec Charger ID (UUID)">
                <input className={INPUT_CLS} placeholder="Uændret" value={zapChargerId} onChange={(e) => setZapChargerId(e.target.value)} />
              </Field>
            </div>
          </div>
        )}

        {driver === "goe" && (
          <Field label="go-eCharger IP / vært (fx 192.168.1.50)">
            <input className={INPUT_CLS} placeholder="Uændret" value={goeHost} onChange={(e) => setGoeHost(e.target.value)} />
          </Field>
        )}

        <div className="flex flex-wrap gap-2 pt-2">
          <button
            type="button"
            disabled={saving}
            onClick={() => void save()}
            className="flex-1 py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px]"
          >
            {saving ? "Gemmer..." : "Gem ladeboks"}
          </button>
          {isAdmin && (
            <button
              type="button"
              onClick={async () => {
                if (!window.confirm(`Slet ladeboksen "${charger.name}"?`)) return;
                try {
                  await api.deleteCharger(charger.id);
                  onToast(`${charger.name} slettet`);
                  onSaved();
                } catch (e) {
                  onToast((e as Error).message, true);
                }
              }}
              className="px-4 py-3 rounded-xl font-semibold text-sm text-[var(--danger)] bg-[var(--danger-soft)] min-h-[44px] inline-flex items-center gap-1.5"
            >
              <Trash2 className="w-4 h-4" /> Slet
            </button>
          )}
        </div>
      </div>
    </ModalSheet>
  );
}

function AddChargerModal({
  vehicles,
  circuits,
  onClose,
  onCreated,
  onToast,
}: {
  vehicles: Vehicle[];
  circuits: Circuit[];
  onClose: () => void;
  onCreated: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}) {
  const [name, setName] = useState("");
  const [driver, setDriver] = useState("ocpp");
  const [maxA, setMaxA] = useState("16");
  const [mainFuse, setMainFuse] = useState("25");
  const [activeVehicleId, setActiveVehicleId] = useState(vehicles[0]?.id || "");
  const [circuitId, setCircuitId] = useState("");
  const [hostOrId, setHostOrId] = useState("");
  const [zapUser, setZapUser] = useState("");
  const [zapPass, setZapPass] = useState("");
  const [saving, setSaving] = useState(false);

  return (
    <ModalSheet open title="Tilføj ladeboks" onClose={onClose}>
      <div className="space-y-3">
        <Field label="Navn">
          <input className={INPUT_CLS} placeholder="fx Carport Zaptec" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Driver">
          <select className={INPUT_CLS} value={driver} onChange={(e) => setDriver(e.target.value)}>
            <option value="ocpp">OCPP 1.6J / 2.0.1</option>
            <option value="zaptec">Zaptec</option>
            <option value="goe">go-eCharger (LAN)</option>
            <option value="ha_bridge">Home Assistant</option>
            <option value="simulator">Simulator</option>
          </select>
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Maks. strøm (A)">
            <input className={INPUT_CLS} type="number" min={6} max={32} value={maxA} onChange={(e) => setMaxA(e.target.value)} />
          </Field>
          <Field label="Hovedsikring (A)">
            <input className={INPUT_CLS} type="number" min={10} max={200} value={mainFuse} onChange={(e) => setMainFuse(e.target.value)} />
          </Field>
        </div>
        <Field label="Aktiv bil">
          <select className={INPUT_CLS} value={activeVehicleId} onChange={(e) => setActiveVehicleId(e.target.value)}>
            <option value="">Automatisk</option>
            {vehicles.map((v) => (
              <option key={v.id} value={v.id}>
                {v.name}
              </option>
            ))}
          </select>
        </Field>
        {circuits.length > 0 && (
          <Field label="Sikringsgruppe">
            <select className={INPUT_CLS} value={circuitId} onChange={(e) => setCircuitId(e.target.value)}>
              <option value="">Ingen</option>
              {circuits.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name} ({c.max_current_a} A)
                </option>
              ))}
            </select>
          </Field>
        )}
        {driver === "zaptec" ? (
          <>
            <Field label="Zaptec Charger ID">
              <input className={INPUT_CLS} value={hostOrId} onChange={(e) => setHostOrId(e.target.value)} />
            </Field>
            <Field label="Zaptec e-mail">
              <input className={INPUT_CLS} value={zapUser} onChange={(e) => setZapUser(e.target.value)} />
            </Field>
            <Field label="Zaptec adgangskode">
              <input className={INPUT_CLS} type="password" value={zapPass} onChange={(e) => setZapPass(e.target.value)} />
            </Field>
          </>
        ) : driver === "goe" ? (
          <Field label="go-e IP / værtsnavn">
            <input className={INPUT_CLS} placeholder="192.168.1.50" value={hostOrId} onChange={(e) => setHostOrId(e.target.value)} />
          </Field>
        ) : driver === "ocpp" ? (
          <Field label="OCPP Charge Point ID">
            <input className={INPUT_CLS} placeholder="min-lader-1" value={hostOrId} onChange={(e) => setHostOrId(e.target.value)} />
          </Field>
        ) : null}
        <button
          type="button"
          disabled={saving || !name.trim()}
          onClick={async () => {
            setSaving(true);
            try {
              const config: Record<string, unknown> = {};
              if (driver === "zaptec") {
                if (hostOrId.trim()) config.id = hostOrId.trim();
                if (zapUser.trim()) config.user = zapUser.trim();
                if (zapPass.trim()) config.password = zapPass.trim();
              } else if (driver === "goe" && hostOrId.trim()) {
                config.host = hostOrId.trim();
              }
              await api.createCharger({
                ...(driver === "ocpp" && hostOrId.trim() ? { id: hostOrId.trim() } : {}),
                name: name.trim(),
                driver,
                max_current: Number(maxA) || 16,
                min_current: 6,
                phases: 3,
                main_fuse_a: Number(mainFuse) || 25,
                active_vehicle_id: activeVehicleId,
                circuit_id: circuitId,
                config,
              });
              onToast(`Ladeboks "${name}" oprettet`);
              onCreated();
            } catch (e) {
              onToast((e as Error).message, true);
            } finally {
              setSaving(false);
            }
          }}
          className="w-full py-3 rounded-xl font-semibold text-sm bg-[var(--charge)] text-white min-h-[44px] inline-flex items-center justify-center gap-2"
        >
          <Power className="w-4 h-4" /> {saving ? "Opretter..." : "Opret ladeboks"}
        </button>
      </div>
    </ModalSheet>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1">
      <span className="block text-xs font-medium text-[var(--ink-muted)]">{label}</span>
      {children}
    </label>
  );
}

function CheckRow({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="flex items-center justify-between gap-3 py-1.5 cursor-pointer text-sm">
      <span>{label}</span>
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
        className="w-4 h-4 accent-[var(--charge)]"
      />
    </label>
  );
}
