import type { AnalysisRecord, SourceDependencies } from "./protocol.ts";
import { directoryAdmits } from "./variable-sources.ts";

interface Entry {
  record: SourceDependencies;
  revision: number;
  fingerprints: Map<string, string>;
  // Whether a buffer's own check recorded this entry, rather than a saved
  // analysis.
  buffer: boolean;
}
interface State {
  root: string;
  sources: Map<string, Entry>;
  files: Map<string, Set<string>>;
  directories: Map<string, Set<string>>;
  events: DependencyEvent[];
  floor: number;
  admission: number;
  fingerprints: Map<string, string>;
}
interface DependencyEvent {
  revision: number;
  path: string;
  fingerprint?: string;
}
// A reserved watcher event. Callers hold it opaquely between reserve() and
// complete() or release().
export interface DependencyFence {
  readonly folder: string;
  readonly root: string;
  readonly file: string;
}
interface Fence extends DependencyFence {
  readonly state: State;
  event?: DependencyEvent;
}
const contains = (directory: string, file: string) =>
  file === directory || file.startsWith(`${directory}/`);
const observesDirectory = (
  directory: SourceDependencies["directories"][number],
  file: string,
) => {
  if (contains(directory.path, file))
    return (
      file === directory.path ||
      file.endsWith("/.gitignore") ||
      directoryAdmits(directory, file)
    );
  if (file === ".gitignore") return true;
  if (!file.endsWith("/.gitignore")) return false;
  return contains(file.slice(0, -"/.gitignore".length), directory.path);
};
// A content fingerprint ends in the file's SHA-256 digest after its metadata.
const withoutDigest = (fingerprint: string) =>
  fingerprint.replace(/:[0-9a-f]{64}$/, "");
const observes = (record: SourceDependencies, file: string) =>
  [...record.files, ...record.identity, ...record.discovery].some(
    (item) => item.path === file,
  ) || record.directories.some((item) => observesDirectory(item, file));

// Dependency ownership and event freshness share one lifecycle. Tokens precede
// scans so even events for previously unknown dependencies reject late results.
export class Dependencies {
  private readonly states = new Map<string, State>();
  private next = 0;
  observationKind(
    folder: string,
    file: string,
  ): "read" | "metadata" | undefined {
    const state = this.states.get(folder);
    const sources = state?.files.get(file);
    if (!state || !sources) return;
    for (const source of sources) {
      const record = state.sources.get(source)!.record;
      if (
        [...record.files, ...record.discovery].some(
          (item) => item.path === file && item.state === "read",
        )
      )
        return "read";
    }
    return "metadata";
  }
  // Root-relative files that the folder's accepted analyses record: sources,
  // their reads and their identity and discovery entries.
  trackedFiles(folder: string): string[] {
    return [...(this.states.get(folder)?.files.keys() ?? [])];
  }
  // Whether completing an event for the file with this fingerprint would
  // affect a source, as complete() decides, without changing any state.
  // A directory observer that does not declare the file has no recorded
  // observation and is always affected; real analyses declare the files their
  // directories admit.
  wouldAffect(folder: string, file: string, fingerprint: string): boolean {
    const state = this.states.get(folder);
    if (!state) return false;
    for (const { entry, metadata } of this.observers(state, file))
      if (
        entry.fingerprints.get(file) !==
        (metadata ? withoutDigest(fingerprint) : fingerprint)
      )
        return true;
    return false;
  }
  // The sources whose records observe the file, and whether each observes
  // only its metadata.
  private *observers(
    state: State,
    file: string,
  ): Generator<{ source: string; entry: Entry; metadata: boolean }> {
    const candidates = new Set(state.files.get(file));
    for (const [directory, sources] of state.directories)
      if (
        observesDirectory(
          { path: directory, state: "directory", members: [] },
          file,
        )
      )
        for (const source of sources) candidates.add(source);
    for (const source of candidates) {
      const entry = state.sources.get(source)!;
      if (!observes(entry.record, file)) continue;
      const reads = [...entry.record.files, ...entry.record.discovery].some(
        (item) => item.path === file && item.state === "read",
      );
      const metadata =
        !reads &&
        [
          ...entry.record.files,
          ...entry.record.identity,
          ...entry.record.discovery,
        ].some((item) => item.path === file);
      yield { source, entry, metadata };
    }
  }
  admissionRevision(folder: string): number {
    return this.states.get(folder)?.admission ?? 0;
  }
  begin(): number {
    return this.next;
  }
  revision(folder: string, source: string): number {
    return this.states.get(folder)?.sources.get(source)?.revision ?? 0;
  }
  // A buffer's own check of an open document. It always replaces the
  // document's source entry, whatever recorded it.
  acceptBuffer(
    folder: string,
    record: AnalysisRecord,
    token: number,
    fingerprints: ReadonlyMap<string, string> = new Map(),
  ): boolean {
    return this.store(
      folder,
      record,
      token,
      false,
      [],
      fingerprints,
      new Set(),
      true,
    );
  }
  // A saved analysis of a whole folder (full) or of selected files.
  accept(
    folder: string,
    record: AnalysisRecord,
    token: number,
    full: boolean,
    // Sources that open, displayed buffers of this folder own. A full report
    // keeps their entries, and a saved report never replaces one that a
    // buffer's own check recorded (see below).
    retained: Iterable<string> = [],
    fingerprints: ReadonlyMap<string, string> = new Map(),
    // Sources whose only displayed result, a closed file's saved result, this
    // report replaces. Their recorded observations of the files they read
    // become this report's.
    replaced: ReadonlySet<string> = new Set(),
  ): boolean {
    return this.store(
      folder,
      record,
      token,
      full,
      retained,
      fingerprints,
      replaced,
      false,
    );
  }
  private store(
    folder: string,
    record: AnalysisRecord,
    token: number,
    full: boolean,
    retained: Iterable<string>,
    fingerprints: ReadonlyMap<string, string>,
    replaced: ReadonlySet<string>,
    buffer: boolean,
  ): boolean {
    const state = this.states.get(folder);
    if (
      state &&
      (state.root !== record.root ||
        token < state.floor ||
        state.events.some(
          (event) =>
            event.revision > token &&
            (!event.fingerprint ||
              fingerprints.get(event.path) !== event.fingerprint) &&
            record.sources.some((source) => observes(source, event.path)),
        ))
    )
      return false;
    const current = state ?? {
      root: record.root,
      sources: new Map(),
      files: new Map(),
      directories: new Map(),
      events: [],
      floor: 0,
      admission: 0,
      fingerprints: new Map(),
    };
    for (const [file, fingerprint] of fingerprints)
      current.fingerprints.set(file, fingerprint);
    const previous = new Map(current.sources);
    const keep = new Set(retained);
    if (full)
      for (const source of current.sources.keys())
        if (!keep.has(source)) current.sources.delete(source);
    for (const source of record.sources) {
      // A displayed buffer keeps the entry its own check recorded. A saved
      // analysis of its source can read different context, such as only the
      // canonical spelling of a template that the buffer opened through an
      // alias in another role, and would drop the reads that refresh the
      // buffer. A saved entry standing in for a buffer check that is still
      // pending or has failed is replaced like any other.
      if (keep.has(source.path) && previous.get(source.path)?.buffer) continue;
      const observed = new Map<string, string>();
      const declared = new Set(
        [...source.files, ...source.identity, ...source.discovery].map(
          (file) => file.path,
        ),
      );
      for (const [file, fingerprint] of previous.get(source.path)
        ?.fingerprints ?? [])
        if (!declared.has(file) && observes(source, file))
          observed.set(file, fingerprint);
      const reads = new Set(
        [...source.files, ...source.discovery]
          .filter((file) => file.state === "read")
          .map((file) => file.path),
      );
      for (const file of declared)
        if (fingerprints.has(file))
          // A report replaces only its own result. Other buffers can still
          // display an older result for this canonical source, so acceptance
          // must not consume the next dependency event on their behalf. A
          // replaced closed-file result has no other display, but only its
          // reads were verified against the bytes the analysis used; a
          // metadata-only observation is taken after the analysis and may
          // postdate what it saw.
          observed.set(
            file,
            (replaced.has(source.path) && reads.has(file)
              ? undefined
              : previous.get(source.path)?.fingerprints.get(file)) ??
              fingerprints.get(file)!,
          );
      current.sources.set(source.path, {
        record: source,
        revision: previous.get(source.path)?.revision ?? 0,
        fingerprints: observed,
        buffer,
      });
    }
    current.files.clear();
    current.directories.clear();
    const index = (
      map: Map<string, Set<string>>,
      key: string,
      source: string,
    ) => {
      const entries = map.get(key) ?? new Set<string>();
      entries.add(source);
      map.set(key, entries);
    };
    for (const [source, entry] of current.sources) {
      for (const file of [
        ...entry.record.files,
        ...entry.record.identity,
        ...entry.record.discovery,
      ])
        index(current.files, file.path, source);
      for (const directory of entry.record.directories)
        index(current.directories, directory.path, source);
    }
    this.states.set(folder, current);
    return true;
  }
  event(
    folder: string,
    root: string,
    file: string,
    fingerprint?: string,
  ): Set<string> | undefined {
    return this.complete(this.reserve(folder, root, file), fingerprint);
  }
  // A watcher event is fenced synchronously, before its fingerprint is known.
  // The pending event has no fingerprint, so acceptance rejects every result
  // that observes the path and was requested before the event. Source
  // revisions, the global token and admission change only when completion
  // confirms a change; an echo completion withdraws the fence instead.
  reserve(folder: string, root: string, file: string): DependencyFence {
    let state = this.states.get(folder);
    if (!state) {
      state = {
        root,
        sources: new Map(),
        files: new Map(),
        directories: new Map(),
        events: [],
        floor: 0,
        admission: 0,
        fingerprints: new Map(),
      };
      this.states.set(folder, state);
    }
    const fence: Fence = { folder, root, file, state };
    if (state.root !== root) return fence;
    // Later than every token already issued. Tokens issued while pending are
    // compared by fingerprint once the event completes.
    fence.event = { revision: this.next + 0.5, path: file };
    state.events.push(fence.event);
    this.trim(state);
    return fence;
  }
  // Releases a fence whose completion no longer applies.
  release(handle: DependencyFence): void {
    const fence = handle as Fence;
    this.withdraw(fence.state, fence.event);
    fence.event = undefined;
  }
  complete(
    handle: DependencyFence,
    fingerprint?: string,
  ): Set<string> | undefined {
    const fence = handle as Fence;
    const { file, state } = fence;
    const reserved = fence.event;
    fence.event = undefined;
    if (this.states.get(fence.folder) !== state) {
      // The folder's graph was removed or replaced while pending. Apply the
      // event to the current graph, as an unfenced event would have done.
      this.withdraw(state, reserved);
      if (!reserved) return new Set();
      return this.complete(
        this.reserve(fence.folder, fence.root, file),
        fingerprint,
      );
    }
    if (!reserved) return new Set();
    const affected = new Set<string>();
    for (const { source, entry, metadata } of this.observers(state, file)) {
      const observed =
        metadata && fingerprint ? withoutDigest(fingerprint) : fingerprint;
      if (observed === undefined || entry.fingerprints.get(file) !== observed)
        affected.add(source);
      if (observed !== undefined) entry.fingerprints.set(file, observed);
    }
    const echo =
      fingerprint !== undefined && state.fingerprints.get(file) === fingerprint;
    if (echo && !affected.size) {
      this.withdraw(state, reserved);
      return;
    }
    if (fingerprint !== undefined) {
      state.fingerprints.set(file, fingerprint);
      if (state.fingerprints.size > 4096)
        state.fingerprints.delete(state.fingerprints.keys().next().value!);
    }
    const revision = ++this.next;
    if (
      file === ".gitignore" ||
      file.endsWith("/.gitignore") ||
      file === ".git/info/exclude"
    )
      state.admission = revision;
    // A trimmed reservation already raised the floor above older tokens.
    reserved.revision = revision;
    reserved.fingerprint = fingerprint;
    for (const source of affected)
      state.sources.get(source)!.revision = revision;
    return affected;
  }
  // Whether this folder's dependency graph observes a root-relative path
  // through a recorded file or a watched directory.
  tracks(folder: string, file: string): boolean {
    const state = this.states.get(folder);
    if (!state) return false;
    const candidates = new Set(state.files.get(file));
    for (const [directory, sources] of state.directories)
      if (
        observesDirectory(
          { path: directory, state: "directory", members: [] },
          file,
        )
      )
        for (const source of sources) candidates.add(source);
    return [...candidates].some((source) =>
      observes(state.sources.get(source)!.record, file),
    );
  }
  private withdraw(state: State, event: DependencyEvent | undefined): void {
    if (!event) return;
    const index = state.events.indexOf(event);
    if (index >= 0) state.events.splice(index, 1);
  }
  private trim(state: State): void {
    if (state.events.length > 4096)
      state.floor = state.events.shift()!.revision;
  }
  remove(folder: string, source?: string): void {
    if (source === undefined) {
      this.states.delete(folder);
      return;
    }
    const state = this.states.get(folder);
    if (state) state.sources.delete(source);
    for (const map of [state?.files, state?.directories])
      if (map)
        for (const [key, sources] of map) {
          sources.delete(source);
          if (!sources.size) map.delete(key);
        }
  }
  clear(): void {
    this.states.clear();
  }
}
