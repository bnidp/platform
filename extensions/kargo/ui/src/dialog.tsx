import * as React from 'react';
import {asBridgeError} from './overview';

interface Props {
    title: string;
    action: string;
    children: React.ReactNode;
    run: () => Promise<void>;
    close: () => void;
}

// A native modal dialog: the browser keeps the focus inside, closes it with Escape and gives the focus back.
export function ConfirmDialog(props: Props) {
    const ref = React.useRef<HTMLDialogElement>(null);
    const cancel = React.useRef<HTMLButtonElement>(null);
    const titleId = React.useId();
    const [state, setState] = React.useState({running: false, error: ''});

    React.useEffect(() => {
        ref.current?.showModal();
        // Not the action: a stray Enter must not promote.
        cancel.current?.focus();
    }, []);

    const confirm = async () => {
        setState({running: true, error: ''});
        try {
            await props.run();
            ref.current?.close();
        } catch (error) {
            const {message, reference} = asBridgeError(error);
            setState({running: false, error: reference === '' ? message : `${message} (reference ${reference})`});
        }
    };

    return (
        <dialog ref={ref} className='kargo-ui__dialog' aria-labelledby={titleId} onClose={props.close}>
            <h3 id={titleId}>{props.title}</h3>
            {props.children}
            {state.error !== '' && (
                <p className='kargo-ui__error' role='alert'>
                    {state.error}
                </p>
            )}
            <div className='kargo-ui__buttons'>
                <button type='button' className='argo-button argo-button--base' disabled={state.running} onClick={() => void confirm()}>
                    {state.running ? 'Working…' : props.action}
                </button>
                <button type='button' ref={cancel} className='argo-button argo-button--base-o' onClick={() => ref.current?.close()}>
                    Cancel
                </button>
            </div>
        </dialog>
    );
}
