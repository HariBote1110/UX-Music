// Typed client for the UX Music contract over the Wails `WailsAPI` binding
// (server/apiruntime_serving.go). Operation ids and request/response types
// come from api/generated/ts; nothing here decides playback or library
// behaviour — it only encodes a request, decodes the completion and turns a
// failure into a ContractError.
//
// Wire shapes (internal/nativebridge/core.go):
//   request    {"requestId", "operationId", "input"}   input = the operation's request object
//   success    {"requestId", "ok": true, "status", "result"}
//   failure    {"requestId", "ok": false, "error": ApiError}

import type { OperationId, OperationMap } from '../../../../../api/generated/ts/operations.js';
import type { components } from '../../../../../api/generated/ts/schema.js';

export type ApiError = components['schemas']['ApiError'];
export type { OperationId, OperationMap };

/** The subset of `window.go.server.WailsAPI` this module uses. */
export interface WailsAPIBinding {
    Invoke(requestJson: string): Promise<string>;
    InvokeUpload?(requestJson: string, body: number[]): Promise<string>;
    CancelRequest(requestId: string): Promise<boolean>;
    Subscribe(requestJson: string): Promise<string>;
    Unsubscribe(subscriptionId: string): Promise<void>;
}

export interface ContractErrorContext {
    operationId?: string;
    requestId?: string;
}

/** A contract failure (FailureResponse.error) as a throwable, keyed by `code`. */
export class ContractError extends Error {
    readonly code: ApiError['code'] | string;
    readonly retryable: boolean;
    readonly details?: ApiError['details'];
    readonly resourceId?: string;
    readonly requiredCapability?: string;
    readonly currentRevision?: string;
    readonly retryAfterMilliseconds?: number;
    readonly operationId?: string;
    readonly requestId?: string;

    constructor(error: ApiError | { code: string; message: string; retryable: boolean; [key: string]: unknown }, context: ContractErrorContext = {}) {
        super(error.message || String(error.code));
        this.name = 'ContractError';
        this.code = error.code;
        this.retryable = Boolean(error.retryable);
        this.details = (error as ApiError).details;
        this.resourceId = (error as ApiError).resourceId;
        this.requiredCapability = (error as ApiError).requiredCapability;
        this.currentRevision = (error as ApiError).currentRevision;
        this.retryAfterMilliseconds = (error as ApiError).retryAfterMilliseconds;
        this.operationId = context.operationId;
        this.requestId = context.requestId;
    }
}

export interface InvokeOptions {
    /** Aborting asks the host to cancel the request; the call then settles with `cancelled`. */
    signal?: AbortSignal;
}

export interface ContractClient {
    invoke<I extends OperationId>(operation: I, request: OperationMap[I]['request'], options?: InvokeOptions): Promise<OperationMap[I]['response']>;
    cancel(requestId: string): Promise<boolean>;
}

function defaultRequestId(): string {
    const uuid = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
        ? crypto.randomUUID()
        : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
    return `req_${uuid}`;
}

function isEnvelope(value: unknown): value is { apiMajor: number; operation: string; result: unknown } {
    if (value === null || typeof value !== 'object') return false;
    const record = value as Record<string, unknown>;
    return typeof record.apiMajor === 'number' && typeof record.operation === 'string' && 'result' in record;
}

function failureFrom(error: unknown, context: ContractErrorContext): ContractError {
    // Wails rejects with the Go error's text when the request could not even be decoded.
    const message = error instanceof Error ? error.message : typeof error === 'string' ? error : 'request failed';
    const known = /^[a-z_]+$/.test(message) ? message : 'invalid_request';
    return new ContractError({ code: known, message, retryable: false }, context);
}

export function createContractClient(
    binding: () => WailsAPIBinding | undefined,
    newRequestId: () => string = defaultRequestId,
): ContractClient {
    return {
        async invoke(operation, request, options = {}) {
            const requestId = newRequestId();
            const context: ContractErrorContext = { operationId: operation, requestId };
            const api = binding();
            if (!api) {
                throw new ContractError({ code: 'capability_unavailable', message: 'WailsAPI binding is not available', retryable: false }, context);
            }
            const onAbort = () => { void api.CancelRequest(requestId); };
            if (options.signal) {
                if (options.signal.aborted) onAbort();
                else options.signal.addEventListener('abort', onAbort, { once: true });
            }
            let raw: string;
            try {
                raw = await api.Invoke(JSON.stringify({ requestId, operationId: operation, input: request }));
            } catch (error) {
                throw failureFrom(error, context);
            } finally {
                options.signal?.removeEventListener('abort', onAbort);
            }
            let completion: { ok?: boolean; result?: unknown; error?: ApiError };
            try {
                completion = JSON.parse(raw);
            } catch {
                throw new ContractError({ code: 'internal_error', message: 'completion is not JSON', retryable: false }, context);
            }
            if (completion.ok === false && completion.error) {
                throw new ContractError(completion.error, context);
            }
            const result = completion.result;
            return (isEnvelope(result) ? result.result : result) as OperationMap[typeof operation]['response'];
        },
        async cancel(requestId) {
            return (await binding()?.CancelRequest(requestId)) ?? false;
        },
    };
}

/** `window.go.server.WailsAPI`, present once Wails has injected the bindings. */
export function getWailsAPIBinding(): WailsAPIBinding | undefined {
    return (window as unknown as { go?: { server?: { WailsAPI?: WailsAPIBinding } } }).go?.server?.WailsAPI;
}

let defaultClient: ContractClient | undefined;
export function getContractClient(): ContractClient {
    defaultClient ??= createContractClient(getWailsAPIBinding);
    return defaultClient;
}
