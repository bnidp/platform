import * as React from 'react';
import {hasFailed, stepLabel, toneOfPhase} from './model';
import {SafeLink, Status, Time, duration} from './parts';
import {Promotion, PullRequest, Step} from './types';

const PR_TEXT: Record<PullRequest['state'], string> = {
    waiting: 'is waiting: review and merge it on GitHub to deploy',
    merging: 'is merged by Kargo as soon as its checks pass',
    merged: 'is merged',
    closed: 'was closed without being merged',
    left: 'is not followed by Kargo any more. If it is still open, close it on GitHub'
};

export function PullRequestLine(props: {pullRequest: PullRequest}) {
    const {url, number, state} = props.pullRequest;
    return (
        <p className={`kargo-ui__pr kargo-ui__pr--${state}`}>
            <i aria-hidden='true' className='fa fa-code-branch' /> <SafeLink url={url}>{`Pull request #${number}`}</SafeLink> {PR_TEXT[state]}.
        </p>
    );
}

function StepLine(props: {step: Step}) {
    const {step} = props;
    return (
        <li>
            <Status tone={step.status === 'Pending' ? 'idle' : toneOfPhase(step.status)} text={stepLabel(step.uses)} />
            <span className='kargo-ui__muted'>
                {' '}
                {step.startedAt !== null && step.finishedAt !== null ? duration(step.startedAt, step.finishedAt) : step.status === 'Pending' ? 'not started' : step.status.toLowerCase()}
            </span>
            {step.message !== '' && <pre className={hasFailed({phase: step.status}) ? 'kargo-ui__error' : undefined}>{step.message}</pre>}
        </li>
    );
}

export function PromotionDetails(props: {promotion: Promotion}) {
    const {promotion} = props;
    const repeated = promotion.steps.some(step => step.message === promotion.message);
    return (
        <div className='kargo-ui__details'>
            {promotion.pullRequest !== null && <PullRequestLine pullRequest={promotion.pullRequest} />}
            {promotion.message !== '' && !repeated && <pre className={hasFailed(promotion) ? 'kargo-ui__error' : undefined}>{promotion.message}</pre>}
            <ol className='kargo-ui__steps'>
                {promotion.steps.map(step => (
                    <StepLine key={step.name} step={step} />
                ))}
            </ol>
        </div>
    );
}

export function by(promotion: Promotion): string {
    return promotion.actor === '' ? 'automatic' : `by ${promotion.actor}`;
}

export function HistoryTable(props: {promotions: Promotion[]}) {
    const [open, setOpen] = React.useState('');
    if (props.promotions.length === 0) {
        return <p className='kargo-ui__muted'>Nothing was promoted yet.</p>;
    }
    return (
        <div className='kargo-ui__scroll'>
            <table className='kargo-ui__table'>
                <thead>
                    <tr>
                        <th scope='col'>Version</th>
                        <th scope='col'>Stage</th>
                        <th scope='col'>Result</th>
                        <th scope='col'>Started</th>
                        <th scope='col'>Took</th>
                        <th scope='col'>By</th>
                        <th scope='col'>
                            <span className='kargo-ui__hidden'>Details</span>
                        </th>
                    </tr>
                </thead>
                <tbody>
                    {props.promotions.map(promotion => {
                        const isOpen = open === promotion.name;
                        return (
                            <React.Fragment key={promotion.name}>
                                <tr>
                                    <td>{promotion.label}</td>
                                    <td>{promotion.env}</td>
                                    <td>
                                        <Status tone={toneOfPhase(promotion.phase)} text={promotion.phase} />
                                    </td>
                                    <td>
                                        <Time time={promotion.createdAt} />
                                    </td>
                                    <td>{promotion.finishedAt === null ? '' : duration(promotion.createdAt, promotion.finishedAt)}</td>
                                    <td>
                                        {promotion.actor === '' ? 'automatic' : promotion.actor}
                                        {promotion.abortedBy !== '' && `, aborted by ${promotion.abortedBy}`}
                                    </td>
                                    <td>
                                        <button
                                            type='button'
                                            className='kargo-ui__link'
                                            aria-expanded={isOpen}
                                            aria-label={`Steps of ${promotion.label} to ${promotion.env}, ${promotion.phase}`}
                                            onClick={() => {
                                                setOpen(isOpen ? '' : promotion.name);
                                            }}>
                                            {isOpen ? 'Hide' : 'Steps'}
                                        </button>
                                    </td>
                                </tr>
                                {isOpen && (
                                    <tr>
                                        <td colSpan={7}>
                                            <PromotionDetails promotion={promotion} />
                                        </td>
                                    </tr>
                                )}
                            </React.Fragment>
                        );
                    })}
                </tbody>
            </table>
        </div>
    );
}
