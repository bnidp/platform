import * as React from 'react';
import * as api from './api';
import {ConfirmDialog} from './dialog';
import {differences, hasFailed, isOlder, lastOf, nextFor, stepLabel, toneOfHealth, versionOf} from './model';
import {SafeLink, Status, Time} from './parts';
import {HistoryTable, PromotionDetails, PullRequestLine, by} from './promotion';
import {Application, Pipeline, Promotion, Stage, Version} from './types';

interface Context {
    app: Application;
    pipeline: Pipeline;
    mayAct: boolean;
    reload: () => Promise<void>;
}

type Ask = {kind: 'promote'; stage: Stage; version: Version} | {kind: 'abort'; promotion: Promotion};

function PromoteDialog(props: Context & {stage: Stage; version: Version; close: () => void}) {
    const {app, pipeline, stage, version, reload, close} = props;
    const older = isOlder(pipeline, stage, version.freight);
    const current = versionOf(pipeline, stage.freight);
    return (
        <ConfirmDialog
            title={`Promote ${version.label} to ${stage.env}?`}
            action={stage.approval ? 'Open the pull request' : 'Promote'}
            close={close}
            run={async () => {
                await api.promote(app, stage.name, version.freight);
                await reload();
            }}>
            <dl className='kargo-ui__facts'>
                <dt>App</dt>
                <dd>{pipeline.app}</dd>
                <dt>Now in {stage.env}</dt>
                <dd>{current?.label ?? 'nothing'}</dd>
                <dt>After this</dt>
                <dd>
                    {version.label}
                    {older && ', an older version'}
                </dd>
            </dl>
            {stage.approval ? (
                <p>
                    Kargo opens a pull request. <strong>Nothing changes in {stage.env} until your team approves and merges it on GitHub.</strong>
                </p>
            ) : (
                <p>This starts at once and needs no further approval.</p>
            )}
            {older && stage.automatic && (
                <p>
                    New versions will <strong>not</strong> be promoted to {stage.env} automatically any more, until you promote the newest one here yourself.
                </p>
            )}
        </ConfirmDialog>
    );
}

function AbortDialog(props: Context & {promotion: Promotion; close: () => void}) {
    const {app, promotion, reload, close} = props;
    return (
        <ConfirmDialog
            title={`Abort the promotion of ${promotion.label} to ${promotion.env}?`}
            action='Abort the promotion'
            close={close}
            run={async () => {
                await api.abort(app, promotion.name);
                await reload();
            }}>
            <p>Kargo stops after the current step. What earlier steps did stays as it is.</p>
            {promotion.pullRequest !== null && (
                <p>
                    <strong>The pull request stays open.</strong> Close it on GitHub too: if it is merged later, Argo CD still deploys it.
                </p>
            )}
        </ConfirmDialog>
    );
}

function WarehouseCard(props: Context) {
    const {app, pipeline, mayAct, reload} = props;
    const {warehouse} = pipeline;
    const newest = pipeline.versions[0];
    const [state, setState] = React.useState({running: false, message: ''});
    const check = async () => {
        setState({running: true, message: ''});
        try {
            await api.refresh(app, warehouse.name);
            await reload();
            setState({running: false, message: 'Kargo is looking for new versions. One that exists appears here within a minute.'});
        } catch (error) {
            setState({running: false, message: error instanceof Error ? error.message : String(error)});
        }
    };
    return (
        <section className='kargo-ui__card' aria-label='Released versions'>
            <h4>Released</h4>
            <div className='kargo-ui__version'>{newest?.label ?? 'nothing yet'}</div>
            {newest === undefined ? (
                <p>Kargo found no version. Release one: push a tag like v0.1.0 to the app&apos;s repository.</p>
            ) : (
                <p>
                    <Time time={newest.discoveredAt} />
                </p>
            )}
            {!warehouse.ready && warehouse.message !== '' && <pre className='kargo-ui__error'>{warehouse.message}</pre>}
            <p className='kargo-ui__muted'>
                {warehouse.checkedAt === null ? (
                    'Not checked yet'
                ) : (
                    <>
                        Checked <Time time={warehouse.checkedAt} />
                    </>
                )}
            </p>
            {mayAct && (
                <button type='button' className='argo-button argo-button--base-o' disabled={state.running} onClick={() => void check()}>
                    Check now
                </button>
            )}
            <p role='status' className='kargo-ui__muted'>
                {state.message}
            </p>
        </section>
    );
}

function ActivePromotion(props: {promotion: Promotion; mayAct: boolean; abort: (promotion: Promotion) => void}) {
    const {promotion, mayAct, abort} = props;
    const pending = promotion.phase === 'Pending';
    return (
        <div className='kargo-ui__active'>
            <Status tone={pending ? 'wait' : 'busy'} text={pending ? `${promotion.label} is queued` : `Promoting ${promotion.label}`} />
            <div className='kargo-ui__muted'>
                {by(promotion)}, <Time time={promotion.createdAt} />
            </div>
            <PromotionDetails promotion={promotion} />
            {mayAct && (
                <button
                    type='button'
                    className='argo-button argo-button--base-o'
                    onClick={() => {
                        abort(promotion);
                    }}>
                    Abort
                </button>
            )}
        </div>
    );
}

function StageCard(props: Context & {stage: Stage; ask: (question: Ask) => void}) {
    const {pipeline, stage, mayAct, ask} = props;
    const current = versionOf(pipeline, stage.freight);
    const next = nextFor(pipeline, stage);
    const last = lastOf(pipeline, stage);
    const failed = stage.active.length === 0 && last !== undefined && hasFailed(last) ? last : undefined;
    const retry = failed && stage.available.includes(failed.freight) ? versionOf(pipeline, failed.freight) : undefined;
    // Kargo promotes by itself again after a promotion of the newest version, also of one that runs already.
    const resume = pipeline.versions.find(version => stage.available.includes(version.freight));
    // A failed version is offered once, as a retry.
    const offer = stage.active.length === 0 && !stage.held && next !== undefined && next.freight !== retry?.freight ? next : undefined;
    return (
        <section className='kargo-ui__card' aria-label={`Stage ${stage.env}`}>
            <h4>
                {stage.env}
                <span className='kargo-ui__tag'>{stage.approval ? 'pull request' : stage.held ? 'automatic, paused' : stage.automatic ? 'automatic' : 'by hand'}</span>
            </h4>
            <div className='kargo-ui__version'>{current?.label ?? 'nothing yet'}</div>
            {stage.freight !== '' && <Status tone={toneOfHealth(stage.health)} text={stage.health} />}
            {stage.message !== '' && stage.freight !== '' && !failed && stage.active.length === 0 && <pre>{stage.message}</pre>}
            {stage.held && (
                <div className='kargo-ui__active'>
                    <p>An older version was chosen by hand, so new versions are not promoted automatically.</p>
                    {mayAct && resume && stage.active.length === 0 && (
                        <button
                            type='button'
                            className='argo-button argo-button--base-o'
                            onClick={() => {
                                ask({kind: 'promote', stage, version: resume});
                            }}>
                            Resume with {resume.label}
                        </button>
                    )}
                </div>
            )}
            <div aria-live='polite'>
                {stage.active.map(promotion => (
                    <ActivePromotion
                        key={promotion.name}
                        promotion={promotion}
                        mayAct={mayAct}
                        abort={which => {
                            ask({kind: 'abort', promotion: which});
                        }}
                    />
                ))}
                {failed && (
                    <div className='kargo-ui__active'>
                        <Status tone='bad' text={`Promotion of ${failed.label} failed`} />
                        <FailureReason promotion={failed} />
                        {mayAct && retry && (
                            <button
                                type='button'
                                className='argo-button argo-button--base'
                                aria-label={`Retry ${retry.label} to ${stage.env}`}
                                onClick={() => {
                                    ask({kind: 'promote', stage, version: retry});
                                }}>
                                Retry
                            </button>
                        )}
                    </div>
                )}
            </div>
            {offer && (
                <div className='kargo-ui__active'>
                    <Status tone='wait' text={`${offer.label} is ready`} />
                    {mayAct && (
                        <button
                            type='button'
                            className='argo-button argo-button--base'
                            onClick={() => {
                                ask({kind: 'promote', stage, version: offer});
                            }}>
                            Promote {offer.label}
                        </button>
                    )}
                </div>
            )}
        </section>
    );
}

function FailureReason(props: {promotion: Promotion}) {
    const {promotion} = props;
    const step = promotion.steps.find(hasFailedStep);
    return (
        <>
            {promotion.pullRequest !== null && <PullRequestLine pullRequest={promotion.pullRequest} />}
            {step && <p>{stepLabel(step.uses)}</p>}
            <pre className='kargo-ui__error'>{step?.message || promotion.message || 'Kargo gave no reason.'}</pre>
        </>
    );
}

function hasFailedStep(step: {status: string}): boolean {
    return hasFailed({phase: step.status});
}

function Compare(props: {pipeline: Pipeline}) {
    const {pipeline} = props;
    const [left, right] = [pipeline.stages.find(stage => stage.env === 'staging'), pipeline.stages.find(stage => stage.env === 'prod')];
    const leftVersion = left && versionOf(pipeline, left.freight);
    const rightVersion = right && versionOf(pipeline, right.freight);
    if (!leftVersion || !rightVersion) {
        return <p className='kargo-ui__muted'>There is something to compare when staging and prod both run a version.</p>;
    }
    const rows = differences(leftVersion, rightVersion);
    if (rows.length === 0) {
        return (
            <p>
                <Status tone='good' text={`Staging and prod run the same version, ${rightVersion.label}.`} />
            </p>
        );
    }
    return (
        <div className='kargo-ui__scroll'>
            <table className='kargo-ui__table'>
                <thead>
                    <tr>
                        <th scope='col'>What differs</th>
                        <th scope='col'>Staging</th>
                        <th scope='col'>Prod</th>
                        <th scope='col'>Changes</th>
                    </tr>
                </thead>
                <tbody>
                    {rows.map(row => (
                        <tr key={row.name}>
                            <th scope='row'>{row.name}</th>
                            <td>{row.left}</td>
                            <td>{row.right}</td>
                            <td>{row.compareUrl !== '' && <SafeLink url={row.compareUrl}>Commits in between</SafeLink>}</td>
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}

// A version is a release of the app and the platform's chart (charts/team, Warehouse). Only the release has a tag.
function VersionLinks(props: {version: Version}) {
    const {version} = props;
    const release = version.commits.find(commit => commit.releaseUrl !== '');
    return (
        <>
            {release && (
                <div>
                    <SafeLink url={release.releaseUrl}>Release {release.tag}</SafeLink>
                </div>
            )}
            {version.commits.map(commit => (
                <div key={commit.repo} className='kargo-ui__content' title={commit.message}>
                    <SafeLink url={commit.url}>
                        {commit.tag === '' ? 'App chart' : 'App code'} {commit.id.slice(0, 7)}
                    </SafeLink>{' '}
                    <span className='kargo-ui__muted'>{commit.message}</span>
                </div>
            ))}
            {version.images.map(image => (
                <div key={image.repo}>
                    <SafeLink url={image.url}>Image {image.tag}</SafeLink>{' '}
                    <span className='kargo-ui__muted' title={image.digest}>
                        {image.digest.slice(0, 19)}
                    </span>
                </div>
            ))}
        </>
    );
}

function VersionTable(props: Context & {ask: (question: Ask) => void}) {
    const {pipeline, mayAct, ask} = props;
    if (pipeline.versions.length === 0) {
        return <p className='kargo-ui__muted'>No version yet.</p>;
    }
    return (
        <div className='kargo-ui__scroll'>
            <table className='kargo-ui__table'>
                <thead>
                    <tr>
                        <th scope='col'>Version</th>
                        <th scope='col'>Runs in</th>
                        <th scope='col'>Verified in</th>
                        <th scope='col'>Contents</th>
                        <th scope='col'>Promote to</th>
                    </tr>
                </thead>
                <tbody>
                    {pipeline.versions.map(version => (
                        <tr key={version.freight}>
                            <th scope='row'>
                                {version.label}
                                <div className='kargo-ui__muted'>
                                    <Time time={version.discoveredAt} />
                                </div>
                            </th>
                            <td>
                                {pipeline.stages
                                    .filter(stage => stage.freight === version.freight)
                                    .map(stage => stage.env)
                                    .join(', ')}
                            </td>
                            <td>
                                {pipeline.stages
                                    .filter(stage => version.verifiedIn.includes(stage.name))
                                    .map(stage => stage.env)
                                    .join(', ')}
                            </td>
                            <td>
                                <VersionLinks version={version} />
                            </td>
                            <td>
                                {mayAct &&
                                    pipeline.stages
                                        .filter(stage => stage.available.includes(version.freight) && stage.freight !== version.freight && stage.active.length === 0)
                                        .map(stage => (
                                            <button
                                                type='button'
                                                key={stage.name}
                                                className='kargo-ui__link'
                                                aria-label={`Promote ${version.label} to ${stage.env}`}
                                                onClick={() => {
                                                    ask({kind: 'promote', stage, version});
                                                }}>
                                                {stage.env}
                                            </button>
                                        ))}
                            </td>
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}

export function PipelineSection(props: Context) {
    const {pipeline} = props;
    const [question, ask] = React.useState<Ask | null>(null);
    const headingId = React.useId();
    const close = () => {
        ask(null);
    };
    return (
        <article className='kargo-ui__pipeline' aria-labelledby={headingId}>
            <h3 id={headingId}>{pipeline.app}</h3>
            <div className='kargo-ui__flow'>
                <WarehouseCard {...props} />
                {pipeline.stages.map(stage => (
                    <React.Fragment key={stage.name}>
                        <i aria-hidden='true' className='fa fa-long-arrow-alt-right kargo-ui__arrow' />
                        <StageCard {...props} stage={stage} ask={ask} />
                    </React.Fragment>
                ))}
            </div>
            <h4>Staging and prod compared</h4>
            <Compare pipeline={pipeline} />
            <h4>Versions</h4>
            <VersionTable {...props} ask={ask} />
            <h4>History</h4>
            <HistoryTable promotions={pipeline.history} />
            {question?.kind === 'promote' && <PromoteDialog {...props} stage={question.stage} version={question.version} close={close} />}
            {question?.kind === 'abort' && <AbortDialog {...props} promotion={question.promotion} close={close} />}
        </article>
    );
}
