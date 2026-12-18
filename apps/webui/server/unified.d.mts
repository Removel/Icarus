import type { IncomingMessage, ServerResponse } from 'node:http';
import type { Duplex } from 'node:stream';

export function createUnifiedApi(
  env: Record<string, string | undefined>,
  origin?: string,
): {
  (req: IncomingMessage, res: ServerResponse, next: () => void): Promise<void>;
  upgrade(req: IncomingMessage, socket: Duplex, head: Buffer): boolean;
};
