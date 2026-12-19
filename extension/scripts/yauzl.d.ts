declare module "yauzl" {
  import type { EventEmitter } from "node:events";
  import type { Readable } from "node:stream";

  export interface Entry {
    fileName: string;
    externalFileAttributes: number;
  }

  export interface ZipFile extends EventEmitter {
    on(event: "error", listener: (error: Error) => void): this;
    on(event: "end", listener: () => void): this;
    on(event: "entry", listener: (entry: Entry) => void): this;
    openReadStream(
      entry: Entry,
      callback: (error: Error | null, stream?: Readable) => void,
    ): void;
    readEntry(): void;
    close(): void;
  }

  export function open(
    path: string,
    options: { lazyEntries?: boolean },
    callback: (error: Error | null, zipfile?: ZipFile) => void,
  ): void;
}
