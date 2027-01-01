export interface DispatchClient {
  enqueue(jobId: string): Promise<void>;
  close(): Promise<void>;
}

export class JobQueue {
  private readonly items: string[] = [];
}

export function createHeader(name: string): string {
  return `x-${name}`;
}
