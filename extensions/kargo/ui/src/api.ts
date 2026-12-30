import {Application, Overview} from './types';

export class BridgeError extends Error {
    readonly code: string;
    readonly reference: string;

    constructor(code: string, message: string, reference: string) {
        super(message);
        this.code = code;
        this.reference = reference;
    }
}

interface Failure {
    code: string;
    message: string;
    reference: string;
}

// Argo CD answers in plain text when it stops a request itself.
function argocdError(status: number): BridgeError {
    switch (status) {
        case 401:
        case 403:
            return new BridgeError('argocd-refused', 'Argo CD did not allow this. If your session has ended, sign in again.', '');
        case 404:
            return new BridgeError('not-installed', 'Argo CD does not know the Kargo extension. Please tell the platform team.', '');
        default:
            return new BridgeError('unavailable', 'The backend of this view is not available. Try again in a moment.', `HTTP ${status}`);
    }
}

async function read<T>(response: Response): Promise<T> {
    if (response.headers.get('Content-Type') !== 'application/json') {
        throw argocdError(response.status);
    }
    if (!response.ok) {
        const failure = (await response.json()) as Failure;
        throw new BridgeError(failure.code, failure.message, failure.reference);
    }
    return (await response.json()) as T;
}

async function send(path: string, init: RequestInit): Promise<Response> {
    try {
        return await fetch(new URL(path, document.baseURI), {...init, credentials: 'same-origin', redirect: 'error'});
    } catch (error) {
        throw new BridgeError('offline', 'Argo CD could not be reached. Check your connection.', String(error));
    }
}

// Argo CD verifies these two against the Application and the rights of the user before it forwards them.
function headersFor(app: Application): Record<string, string> {
    return {
        'Argocd-Application-Name': `${app.metadata.namespace}:${app.metadata.name}`,
        'Argocd-Project-Name': app.spec.project
    };
}

export async function getOverview(app: Application): Promise<Overview> {
    return read<Overview>(await send('extensions/kargo/pipelines', {headers: headersFor(app)}));
}

export const RANGES = ['1h', '6h', '24h', '7d'] as const;
export type Range = (typeof RANGES)[number];

// What to show of the app is decided by the bridge, from the Application. The page chooses the range, nothing else.
export async function getAnswer<T>(app: Application, path: string, range: Range): Promise<T> {
    return read<T>(await send(`extensions/kargo/app/${path}?range=${range}`, {headers: headersFor(app)}));
}

async function post(app: Application, path: string, body: Record<string, string>): Promise<void> {
    const response = await send(`extensions/kargo${path}`, {
        method: 'POST',
        headers: {...headersFor(app), 'Content-Type': 'application/json'},
        body: JSON.stringify(body)
    });
    await read<Record<string, string>>(response);
}

export function promote(app: Application, stage: string, freight: string): Promise<void> {
    return post(app, '/promotions', {stage, freight});
}

export function abort(app: Application, promotion: string): Promise<void> {
    return post(app, '/promotions/abort', {promotion});
}

export function refresh(app: Application, warehouse: string): Promise<void> {
    return post(app, '/warehouses/refresh', {warehouse});
}

export async function listApplications(): Promise<Application[]> {
    const fields = 'items.metadata.name,items.metadata.namespace,items.spec.project';
    const list = await read<{items: Application[] | null}>(await send(`api/v1/applications?fields=${fields}`, {}));
    return list.items ?? [];
}
