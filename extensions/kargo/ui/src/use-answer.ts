import * as React from 'react';
import {BridgeError, getAnswer} from './api';
import {asBridgeError} from './overview';
import {Application} from './types';

// What somebody looks at: an Application, or one of its resources.
export interface Target {
    application: Application;
    resource: {kind: string; name: string} | null;
}

interface Answer<T> {
    question: string;
    value: T | null;
    error: BridgeError | null;
}

// Asked when a view opens, for another choice, and on demand. Nothing polls: the numbers are in the stores anyway.
export function useAnswer<T>(target: Target, path: string, choices: Record<string, string>, round: number): {value: T | null; error: BridgeError | null; reload: () => void} {
    const [answer, setAnswer] = React.useState<Answer<T> | null>(null);
    const [attempt, setAttempt] = React.useState(0);
    const {name, namespace} = target.application.metadata;
    const {project} = target.application.spec;
    // The bridge refuses a choice without a value.
    const query = new URLSearchParams(Object.entries({...choices, ...target.resource}).filter(([, value]) => value !== '')).toString();
    const url = query === '' ? path : `${path}?${query}`;
    const question = `${namespace}/${name} ${url} ${round} ${attempt}`;
    React.useEffect(() => {
        let wanted = true;
        const show = (value: T | null, error: BridgeError | null) => {
            if (wanted) {
                setAnswer({question, value, error});
            }
        };
        getAnswer<T>({metadata: {name, namespace}, spec: {project}}, url).then(
            value => {
                show(value, null);
            },
            (error: unknown) => {
                show(null, asBridgeError(error));
            }
        );
        return () => {
            wanted = false;
        };
    }, [name, namespace, project, url, question]);
    // What was said to another question is not shown, so that nobody reads old numbers under a new range.
    const current = answer?.question === question ? answer : null;
    return {
        value: current?.value ?? null,
        error: current?.error ?? null,
        reload: () => {
            setAttempt(attempt + 1);
        }
    };
}
