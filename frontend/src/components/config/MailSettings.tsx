import { useState, type ReactNode, type SubmitEvent } from "react";
import {
  CalendarClock,
  Copy,
  ExternalLink,
  FlaskConical,
  PlugZap,
  RefreshCw,
  ShieldCheck,
  Unplug,
} from "lucide-react";
import { useInvalidate, useVersion } from "@/atoms/refresh";
import type { OpResult } from "@/services/contract";
import {
  MailSyncService,
  openExternal,
  type EngineStatus,
  type EngineTest,
  type MailState,
} from "@/services/mailsync";
import { failed } from "@/lib/result";
import { notify } from "@/lib/notify";
import { useQuery } from "@/lib/useQuery";
import { formatCLP } from "@/lib/format";
import {
  ENGINE_GUIDES,
  PROVIDERS,
  currentPlatform,
  dayText,
  engineState,
  errorKindText,
  lastReadText,
  nextReadText,
  providerOf,
  type ProviderId,
} from "@/lib/mailsetup";
import { Link } from "../Link";
import {
  Badge,
  Button,
  Callout,
  ConfirmAction,
  Field,
  IconButton,
  Input,
  QueryError,
  Section,
  Select,
  SegmentedControl,
  SkeletonRows,
  Textarea,
} from "../ui";

const todayISO = () => {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

// MailSettings sets up the purchase emails (desktop only): the mailbox, read over IMAP with an
// app password the app helps create, and the AI installed on this computer that reads them.
export function MailSettings() {
  const version = useVersion("settings");
  const invalidate = useInvalidate();
  const [detect, setDetect] = useState(0);
  const state = useQuery(`mail:${version}`, async () => {
    const res = await MailSyncService.GetMailState();
    if (res.error || !res.data)
      throw new Error(res.error?.message ?? "estado del correo no disponible");
    return res.data;
  });
  // Detecting the engines runs each CLI once: only on demand, not on every settings change.
  const engines = useQuery(`engines:${detect}`, async () => {
    const res = await MailSyncService.ListAIEngines();
    if (res.error) throw new Error(res.error.message);
    return res.data ?? [];
  });

  if (state.status === "error")
    return (
      <QueryError
        message={state.error}
        onRetry={() => invalidate("settings")}
      />
    );
  if (!state.data) return <SkeletonRows rows={6} />;
  return (
    // Keyed by what was saved, so the form starts again from the stored values after a save.
    <MailSetup
      key={`${state.data.username}|${state.data.host}|${state.data.engine}|${state.data.startDate}`}
      state={state.data}
      engines={engines.data}
      enginesError={engines.status === "error" ? engines.error : ""}
      detecting={engines.status === "loading"}
      onRedetect={() => setDetect((n) => n + 1)}
      onChanged={() => invalidate("settings")}
    />
  );
}

function MailSetup({
  state,
  engines,
  enginesError,
  detecting,
  onRedetect,
  onChanged,
}: {
  state: MailState;
  engines: EngineStatus[] | undefined;
  enginesError: string;
  detecting: boolean;
  onRedetect: () => void;
  onChanged: () => void;
}) {
  const [provider, setProvider] = useState<ProviderId>(
    state.configured ? providerOf(state.host).id : "gmail",
  );
  const [host, setHost] = useState(state.configured ? state.host : "");
  const [port, setPort] = useState(String(state.configured ? state.port : 993));
  const [username, setUsername] = useState(state.username);
  const [password, setPassword] = useState("");
  const [folder, setFolder] = useState(
    state.configured ? state.folder : "INBOX",
  );
  const [startDate, setStartDate] = useState(
    state.configured ? state.startDate : todayISO(),
  );
  const [autoSync, setAutoSync] = useState(
    state.configured ? state.autoSync : true,
  );
  const [reviewAll, setReviewAll] = useState(state.reviewAll);
  const [readAll, setReadAll] = useState(state.readAll);
  const [extra, setExtra] = useState(state.extra);
  const [engine, setEngine] = useState(state.engine || "auto");
  const [model, setModel] = useState(state.model);
  const [notes, setNotes] = useState(state.notes);
  const [localOnly, setLocalOnly] = useState(state.localOnly);
  const [fallback, setFallback] = useState(
    state.configured ? state.fallback : true,
  );
  const [busy, setBusy] = useState<"save" | "test" | "sync" | null>(null);

  const prov = PROVIDERS.find((p) => p.id === provider)!;
  // The chosen engine's models (Ollama's downloaded ones, the CLIs' lists), keeping a saved one the
  // list no longer shows so it is never dropped silently.
  const chosen = engines?.find((e) => e.id === engine);
  const listed = chosen?.models ?? [];
  const models =
    model !== "" && !listed.includes(model) ? [model, ...listed] : listed;

  async function save(e: SubmitEvent) {
    e.preventDefault();
    setBusy("save");
    try {
      const res = await MailSyncService.SaveMailAccount({
        host: prov.host || host,
        port: Number(port) || 0,
        username,
        password,
        folder,
        startDate,
        autoSync,
        readAll,
        reviewAll,
        extra,
        engine,
        model: engine === "auto" ? "" : model,
        notes,
        localOnly,
        fallback,
      });
      if (failed(res)) return;
      setPassword("");
      // A new mailbox or password is tried at once: a typo shows here, not at the first read.
      if (!state.configured || password !== "") {
        if (!failed(await MailSyncService.TestMailConnection()))
          notify("Correo conectado.", "success");
      } else {
        notify("Cambios guardados.", "success");
      }
      onChanged();
    } finally {
      setBusy(null);
    }
  }

  async function run(
    kind: "test" | "sync",
    op: () => Promise<OpResult>,
    ok: string,
  ) {
    setBusy(kind);
    try {
      if (!failed(await op())) notify(ok, "success");
      onChanged();
    } finally {
      setBusy(null);
    }
  }

  return (
    <form onSubmit={(e) => void save(e)} className="space-y-6">
      <Section title="Tu correo">
        <div className="space-y-4">
          <p className="text-sm text-fg-muted">
            La app revisa tus correos nuevos, la IA de tu computador reconoce
            las compras (alertas del banco, comprobantes de tiendas y de Mercado
            Pago) y las agrega a tus gastos. Lo dudoso queda en{" "}
            <Link to={{ page: "importar", tab: "bandeja" }}>Importar</Link> para
            que lo revises. Nunca marca correos como leídos ni vuelve a leer los
            ya revisados.
          </p>

          {state.configured && (
            <MailStatus
              state={state}
              engines={engines ?? []}
              busy={busy}
              onRun={run}
              onChanged={onChanged}
            />
          )}

          <SegmentedControl
            label="Proveedor de correo"
            value={provider}
            options={PROVIDERS.map((p) => ({ value: p.id, label: p.label }))}
            onChange={setProvider}
          />
          <ol className="list-decimal space-y-2 pl-5 text-sm text-fg">
            {prov.steps.map((step) => (
              <li key={step.text} className="space-y-1.5">
                <p>{step.text}</p>
                {step.link && (
                  <Button
                    variant="secondary"
                    size="sm"
                    iconEnd={ExternalLink}
                    onClick={() => void openExternal(step.link!.url)}
                  >
                    {step.link.label}
                  </Button>
                )}
              </li>
            ))}
          </ol>

          {provider === "otro" && (
            <div className="grid grid-cols-[1fr_7rem] gap-3">
              <Field label="Servidor IMAP">
                <Input
                  value={host}
                  onChange={(e) => setHost(e.target.value)}
                  placeholder="imap.ejemplo.com"
                  required
                />
              </Field>
              <Field label="Puerto">
                <Input
                  inputMode="numeric"
                  value={port}
                  onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))}
                />
              </Field>
            </div>
          )}
          <Field label="Tu correo">
            <Input
              type="email"
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              required
            />
          </Field>
          <Field
            label={prov.passwordLabel}
            hint={
              state.hasPassword
                ? "Guardada solo en este computador. Escribe otra para cambiarla."
                : "Se guarda solo en este computador, nunca en tus respaldos."
            }
          >
            <Input
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required={!state.hasPassword}
            />
          </Field>
        </div>
      </Section>

      <Section
        title="La IA que lee los correos"
        action={
          <Button
            variant="quiet"
            size="sm"
            icon={RefreshCw}
            loading={detecting}
            onClick={onRedetect}
          >
            Volver a detectar
          </Button>
        }
      >
        <EnginesPanel
          engines={engines}
          error={enginesError}
          engine={engine}
          model={model}
          onRetry={onRedetect}
        />
        <div className="mt-4 grid gap-3 sm:grid-cols-2">
          <Field
            label="Usar"
            hint="Automático elige la primera lista: Claude, Codex, Gemini y al final la IA local."
          >
            <Select
              value={engine}
              onChange={(e) => {
                setEngine(e.target.value);
                setModel(""); // a model name belongs to its engine
              }}
            >
              <option value="auto">Automático (recomendado)</option>
              {(engines ?? []).map((e) => (
                <option key={e.id} value={e.id}>
                  {e.label}
                </option>
              ))}
            </Select>
          </Field>
          {engine !== "auto" && (
            <Field
              label="Modelo"
              hint={
                engine === "ollama"
                  ? "Vacío = el primero que tengas descargado."
                  : "Los más grandes leen mejor los correos difíciles, pero tardan más y gastan más de tu plan."
              }
            >
              <Select value={model} onChange={(e) => setModel(e.target.value)}>
                <option value="">
                  {engine === "ollama"
                    ? "El primero disponible"
                    : "El que usa por defecto"}
                </option>
                {models.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </Select>
            </Field>
          )}
        </div>
        <div className="mt-3">
          <Field
            label="Indicaciones para la IA (opcional)"
            hint={`Cuéntale lo que sabes de tus correos y compras: se suman a sus instrucciones en cada revisión. ${notes.length}/1000.`}
          >
            <Textarea
              rows={3}
              maxLength={1000}
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="Las transferencias a personas no son compras. Los cobros de streaming van en la categoría Suscripciones."
            />
          </Field>
        </div>
        <div className="mt-3 space-y-2">
          <Check
            checked={localOnly}
            onChange={setLocalOnly}
            disabled={engine !== "auto" && engine !== "ollama"}
          >
            Solo IA local: los correos nunca salen de este computador
          </Check>
          <Check checked={fallback} onChange={setFallback}>
            Si la IA elegida no puede (límite de uso, sin sesión), usar la
            siguiente que esté lista
          </Check>
        </div>
      </Section>

      <Section title="Qué hacer con las compras">
        <div className="space-y-3">
          <Check checked={reviewAll} onChange={setReviewAll}>
            Dejar todas las compras en Importar para revisarlas una por una
          </Check>
          {!reviewAll && (
            <p className="text-xs text-fg-subtle">
              Se agrega sola una compra en pesos, en un pago y con categoría
              clara; si ya la anotaste a mano, se une a ese gasto. Quedan para
              revisar los abonos, otras monedas, compras en cuotas, posibles
              duplicados y lo que no tenga categoría. Para deshacer una,
              bórrala: vuelve a Importar.
            </p>
          )}
          <Check checked={autoSync} onChange={setAutoSync}>
            Revisar solo, al abrir la app y cada 30 minutos mientras está
            abierta
          </Check>
          <div className="grid gap-3 sm:grid-cols-2">
            {/* Only the first read starts at a date; once connected, «Volver a leer desde…» does it. */}
            {!state.configured && (
              <Field
                label="Leer correos desde"
                hint="Solo para la primera revisión; después lee únicamente los correos nuevos."
              >
                <Input
                  type="date"
                  value={startDate}
                  onChange={(e) => setStartDate(e.target.value)}
                  required
                />
              </Field>
            )}
            <Field label="Carpeta">
              <Input
                value={folder}
                onChange={(e) => setFolder(e.target.value)}
                placeholder="INBOX"
              />
            </Field>
          </div>
          <Field
            label="Remitentes o palabras extra (opcional)"
            hint="Separados por coma. Sirve si un comercio no usa palabras como «compra» o «pago» en sus correos."
          >
            <Input
              value={extra}
              onChange={(e) => setExtra(e.target.value)}
              placeholder="tienda.cl, boleta"
            />
          </Field>
          <Check checked={readAll} onChange={setReadAll}>
            Mandar todos los correos nuevos a la IA, no solo los que parecen
            compras (usa más de tu plan)
          </Check>
        </div>
      </Section>

      <div className="flex justify-end">
        <Button
          type="submit"
          loading={busy === "save"}
          disabled={busy !== null}
        >
          {state.configured ? "Guardar cambios" : "Conectar correo"}
        </Button>
      </div>
    </form>
  );
}

// MailStatus: how the last read went and the actions on a connected mailbox.
function MailStatus({
  state,
  engines,
  busy,
  onRun,
  onChanged,
}: {
  state: MailState;
  engines: EngineStatus[];
  busy: "save" | "test" | "sync" | null;
  onRun: (
    kind: "test" | "sync",
    op: () => Promise<OpResult>,
    ok: string,
  ) => Promise<void>;
  onChanged: () => void;
}) {
  const [rereadOpen, setRereadOpen] = useState(false);
  const [since, setSince] = useState(state.startDate || todayISO());
  const syncing = state.syncing || busy === "sync";

  // Re-reading forgets where the last read ended and reads from `since` at once; what is already
  // in the inbox is skipped by its reference, so nothing doubles.
  const reread = () => {
    setRereadOpen(false);
    void onRun(
      "sync",
      async () => {
        const res = await MailSyncService.ResyncMailFrom(since);
        return res.error ? res : MailSyncService.SyncNow();
      },
      `Volviendo a leer desde el ${dayText(since)}: te aviso al terminar.`,
    );
  };

  return (
    <div className="space-y-3 rounded-lg bg-sunken p-4 ring-1 ring-inset ring-line">
      <p className="text-sm text-fg">
        Conectado como <strong>{state.username}</strong>
      </p>
      <div className="space-y-1 text-xs" aria-live="polite">
        <p className="text-fg-muted">{lastReadText(state, engines)}</p>
        <p className="text-fg-subtle">{nextReadText(state)}</p>
      </div>
      {state.lastError && (
        <Callout tone="negative" role="alert">
          {state.lastError}
        </Callout>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="secondary"
          size="sm"
          icon={RefreshCw}
          loading={syncing}
          disabled={busy !== null || state.syncing}
          onClick={() =>
            void onRun(
              "sync",
              () => MailSyncService.SyncNow(),
              "Revisando el correo: te aviso al terminar.",
            )
          }
        >
          {state.syncing ? "Revisando…" : "Revisar ahora"}
        </Button>
        <Button
          variant="secondary"
          size="sm"
          icon={CalendarClock}
          disabled={busy !== null || state.syncing}
          aria-expanded={rereadOpen}
          onClick={() => setRereadOpen((open) => !open)}
        >
          Volver a leer desde…
        </Button>
        <Button
          variant="secondary"
          size="sm"
          icon={PlugZap}
          loading={busy === "test"}
          disabled={busy !== null}
          onClick={() =>
            void onRun(
              "test",
              () => MailSyncService.TestMailConnection(),
              "La conexión funciona.",
            )
          }
        >
          Probar conexión
        </Button>
        <span className="ml-auto">
          <ConfirmAction
            label="Desconectar"
            icon={Unplug}
            question="¿Desconectar el correo? Lo ya importado se queda."
            confirmLabel="Desconectar"
            onConfirm={async () => {
              if (!failed(await MailSyncService.DisconnectMail()))
                notify("Correo desconectado.", "success");
              onChanged();
            }}
          />
        </span>
      </div>
      {rereadOpen && (
        // Not a <form>: this block sits inside the settings form, and Enter must not save it.
        <div className="flex flex-wrap items-end gap-2 rounded-md bg-panel p-3 ring-1 ring-inset ring-line">
          <Field
            label="Volver a leer desde"
            hint="Lo que ya está en Importar no se duplica. Los correos que no eran compras vuelven a pasar por la IA."
          >
            <Input
              type="date"
              value={since}
              max={todayISO()}
              onChange={(e) => setSince(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== "Enter") return;
                e.preventDefault();
                if (since) reread();
              }}
            />
          </Field>
          <Button
            size="sm"
            icon={RefreshCw}
            disabled={!since || syncing}
            onClick={reread}
          >
            Volver a leer
          </Button>
          <Button
            variant="quiet"
            size="sm"
            onClick={() => setRereadOpen(false)}
          >
            Cancelar
          </Button>
        </div>
      )}
    </div>
  );
}

function EnginesPanel({
  engines,
  error,
  engine,
  model,
  onRetry,
}: {
  engines: EngineStatus[] | undefined;
  error: string;
  engine: string;
  model: string;
  onRetry: () => void;
}) {
  if (error) return <QueryError message={error} onRetry={onRetry} />;
  if (!engines)
    return (
      <SkeletonRows rows={4} label="Buscando las IA de este computador…" />
    );
  const ready = engines.some((e) => e.state === "ready");
  return (
    <div className="space-y-3">
      <p className="text-sm text-fg-muted">
        Se usan las IA que ya tienes en este computador, con tu propia cuenta:
        sin claves ni cobros extra, solo la cuota de tu plan.
      </p>
      {!ready && (
        <Callout tone="caution" title="Aún no hay una IA lista">
          Instala una de estas (o inicia sesión en la que ya tengas) y pulsa
          «Volver a detectar». La más simple de dejar lista es la que ya pagas;
          la IA local es gratis y privada, pero más lenta.
        </Callout>
      )}
      <ul className="space-y-3">
        {engines.map((e) => (
          // «Probar» tries the model chosen for that engine, if any.
          <EngineCard key={e.id} st={e} model={e.id === engine ? model : ""} />
        ))}
      </ul>
      <p className="flex items-start gap-2 text-xs text-fg-subtle">
        <ShieldCheck aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
        Claude, Codex y Gemini leen el texto de cada correo de compra en sus
        servidores, con tu cuenta: revisa en cada una si permites que usen tus
        datos para entrenar. La IA local no saca nada de tu computador.
      </p>
    </div>
  );
}

function EngineCard({ st, model }: { st: EngineStatus; model: string }) {
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<EngineTest | null>(null);
  const state = engineState(st);
  const guide = ENGINE_GUIDES[st.id];

  async function test() {
    setTesting(true);
    setResult(null);
    try {
      const res = await MailSyncService.TestAIEngine(st.id, model);
      if (!failed(res) && res.data) setResult(res.data);
    } finally {
      setTesting(false);
    }
  }

  return (
    <li className="rounded-lg p-4 ring-1 ring-inset ring-line">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium text-fg">{st.label}</span>
        <Badge tone={state.tone}>{state.text}</Badge>
        {st.local && <Badge tone="info">En tu computador</Badge>}
        {st.state === "ready" && (
          <span className="ml-auto">
            <Button
              variant="secondary"
              size="sm"
              icon={FlaskConical}
              loading={testing}
              onClick={() => void test()}
            >
              {testing ? "Probando…" : "Probar"}
            </Button>
          </span>
        )}
      </div>
      {(st.version || st.detail) && (
        <p className="mt-1 text-xs text-fg-subtle">
          {[st.version, st.detail].filter(Boolean).join(" · ")}
        </p>
      )}
      {result && <TestOutcome r={result} />}
      {st.state !== "ready" && guide && (
        <details className="mt-2 text-sm">
          <summary className="cursor-pointer text-accent-fg">
            Cómo dejarla lista
          </summary>
          <div className="mt-2 space-y-2 text-fg">
            <p className="text-fg-muted">{guide.need}</p>
            {st.state === "not_installed" && (
              <InstallCommand guide={guide.install} />
            )}
            <p>{guide.signIn}</p>
            {guide.model && <CommandLine command={guide.model} />}
            <Button
              variant="secondary"
              size="sm"
              iconEnd={ExternalLink}
              onClick={() => void openExternal(guide.url)}
            >
              Abrir la guía oficial
            </Button>
          </div>
        </details>
      )}
    </li>
  );
}

function TestOutcome({ r }: { r: EngineTest }) {
  const seconds = (r.millis / 1000).toFixed(1);
  if (r.errorKind) {
    return (
      <Callout tone="negative" className="mt-3">
        No pudo leer el correo de ejemplo: {errorKindText(r.errorKind)}.
      </Callout>
    );
  }
  const read = r.purchase
    ? `${formatCLP(r.amount)} · ${r.merchant} · ${r.date}${r.category ? ` · ${r.category}` : ""}`
    : "no vio una compra";
  return (
    <Callout tone={r.correct ? "positive" : "caution"} className="mt-3">
      {r.correct
        ? `Leyó bien el correo de ejemplo en ${seconds} s: ${read}.`
        : `Lo leyó distinto de lo esperado (${seconds} s): ${read}.`}
    </Callout>
  );
}

function InstallCommand({
  guide,
}: {
  guide: Partial<Record<"mac" | "windows", string>>;
}) {
  const platform = currentPlatform();
  const cmd = guide[platform];
  if (!cmd)
    return (
      <p className="text-fg-muted">
        Para instalarla en este sistema, sigue la guía oficial.
      </p>
    );
  return (
    <>
      <p>
        {platform === "windows"
          ? "Instálala pegando esto en PowerShell:"
          : "Instálala pegando esto en la app Terminal:"}
      </p>
      <CommandLine command={cmd} />
    </>
  );
}

function CommandLine({ command }: { command: string }) {
  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      notify("Comando copiado.", "success");
    } catch {
      notify("No se pudo copiar: selecciónalo y cópialo a mano.");
    }
  }
  return (
    <div className="flex items-center gap-2 rounded-md bg-sunken px-3 py-1.5 ring-1 ring-inset ring-line">
      <code className="min-w-0 flex-1 select-all break-all font-mono text-xs text-fg">
        {command}
      </code>
      <IconButton
        label="Copiar comando"
        icon={Copy}
        size="sm"
        onClick={() => void copy()}
      />
    </div>
  );
}

function Check({
  checked,
  onChange,
  disabled,
  children,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
  children: ReactNode;
}) {
  return (
    <label
      className={`flex min-h-6 items-start gap-2 text-sm text-fg ${disabled ? "opacity-50" : ""}`}
    >
      <input
        type="checkbox"
        className="mt-0.5 size-4 shrink-0 accent-accent"
        checked={checked && !disabled}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>{children}</span>
    </label>
  );
}
