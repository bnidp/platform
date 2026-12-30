import * as React from 'react';
import {BridgeError, listApplications} from './api';
import {summarize} from './model';
import {ObserveTab, ResourceTab, hasWorkload} from './observe';
import {asBridgeError, useOverview} from './overview';
import {Boundary, ErrorNotice, Loading, Status} from './parts';
import {PipelineSection} from './pipeline';
import styles from './styles.css';
import {Application, Overview, Resource} from './types';

const TITLE = 'Pipeline';
const OBSERVE_TITLE = 'Metrics & Logs';
const OBSERVE_ICON = 'fa-chart-area';
// What has pods, by API group. The bridge knows the same kinds (resource.go).
const OBSERVED: [string, string][] = [
    ['', 'Pod'],
    ['apps', 'Deployment'],
    ['apps', 'ReplicaSet'],
    ['apps', 'StatefulSet'],
    ['argoproj.io', 'Rollout'],
    ['batch', 'CronJob'],
    ['batch', 'Job'],
    ['postgresql.cnpg.io', 'Cluster']
];

type AppComponent = React.ComponentType<{application: Application}>;

// Argo CD 3.6, ui/src/app/shared/services/extensions-service.ts.
declare global {
    interface Window {
        extensionsAPI: {
            registerAppViewExtension: (component: AppComponent, title: string, icon: string, shouldDisplay: (app: Application) => boolean) => void;
            registerResourceExtension: (component: React.ComponentType<{application: Application; resource: Resource}>, group: string, kind: string, title: string, options: {icon: string}) => void;
            registerStatusPanelExtension: (
                component: React.ComponentType<{application: Application; openFlyout: () => void}>,
                title: string,
                id: string,
                flyout: AppComponent
            ) => void;
            registerSystemLevelExtension: (component: React.ComponentType, title: string, path: string, icon: string) => void;
        };
    }
}

function pipelinesOf(overview: Overview): Overview['pipelines'] {
    return overview.app === '' ? overview.pipelines : overview.pipelines.filter(pipeline => pipeline.app === overview.app);
}

function PipelineTab(props: {application: Application}) {
    const {overview, error, reload} = useOverview(props.application);
    const pipelines = overview === null ? [] : pipelinesOf(overview);
    return (
        <div className='kargo-ui'>
            {error && <ErrorNotice error={error} retry={() => void reload()} />}
            {!overview && !error && <Loading />}
            {overview && !overview.mayAct && (
                <p className='kargo-ui__notice'>
                    <i aria-hidden='true' className='fa fa-eye' />
                    You can look at this pipeline. Only members of team {overview.project} can promote.
                </p>
            )}
            {overview && pipelines.length === 0 && <p className='kargo-ui__empty'>Kargo has no pipeline for this Application. Apps get one when they are added to the catalog.</p>}
            {overview &&
                pipelines.map(pipeline => <PipelineSection key={pipeline.app} app={props.application} pipeline={pipeline} mayAct={overview.mayAct} reload={reload} />)}
        </div>
    );
}

function StatusItem(props: {application: Application; openFlyout: () => void}) {
    const {overview, error} = useOverview(props.application);
    const [pipeline, ...others] = overview === null ? [] : pipelinesOf(overview);
    if (error?.code === 'no-pipelines' || (overview && !pipeline)) {
        return null;
    }
    const summary = pipeline && summarize(pipeline);
    return (
        <div className='application-status-panel__item kargo-ui'>
            <div style={{lineHeight: '19.5px', marginBottom: '0.3em'}}>
                <label className='kargo-ui__label'>PROMOTION</label>
            </div>
            <div className='application-status-panel__item-value'>
                <button type='button' className='kargo-ui__link kargo-ui__summary' onClick={props.openFlyout}>
                    {others.length > 0 ? (
                        <Status tone='idle' text={`${others.length + 1} pipelines`} />
                    ) : summary ? (
                        <Status tone={summary.tone} text={summary.text} />
                    ) : error ? (
                        <Status tone='bad' text='Kargo is not available' />
                    ) : (
                        <Status tone='busy' text='Loading' />
                    )}
                </button>
            </div>
            {pipeline && others.length === 0 && (
                <div className='application-status-panel__item-name'>
                    {pipeline.stages.map(stage => `${stage.env} ${pipeline.versions.find(version => version.freight === stage.freight)?.label ?? 'nothing yet'}`).join(', ')}
                </div>
            )}
        </div>
    );
}

function pipelineUrl(app: Application): string {
    return new URL(`applications/${encodeURIComponent(app.metadata.namespace)}/${encodeURIComponent(app.metadata.name)}?view=${TITLE}`, document.baseURI).href;
}

function TeamRows(props: {entry: Application; applications: Application[]}) {
    const {overview, error, reload} = useOverview(props.entry);
    if (error?.code === 'no-pipelines') {
        return null;
    }
    return (
        <section className='kargo-ui__pipeline'>
            <h3>{props.entry.spec.project}</h3>
            {error && <ErrorNotice error={error} retry={() => void reload()} />}
            {!overview && !error && <Loading />}
            {overview && overview.pipelines.length === 0 && <p className='kargo-ui__empty'>This team has no app yet.</p>}
            {overview && overview.pipelines.length > 0 && (
                <div className='kargo-ui__scroll'>
                    <table className='kargo-ui__table'>
                        <thead>
                            <tr>
                                <th scope='col'>App</th>
                                <th scope='col'>Now</th>
                                <th scope='col'>Released</th>
                                <th scope='col'>Staging</th>
                                <th scope='col'>Prod</th>
                            </tr>
                        </thead>
                        <tbody>
                            {overview.pipelines.map(pipeline => {
                                const own = props.applications.find(app => app.metadata.name === `${pipeline.app}-staging`);
                                const running = (env: string) => {
                                    const stage = pipeline.stages.find(candidate => candidate.env === env);
                                    return pipeline.versions.find(version => version.freight === stage?.freight)?.label ?? 'nothing yet';
                                };
                                return (
                                    <tr key={pipeline.app}>
                                        <th scope='row'>
                                            <a href={pipelineUrl(own ?? props.entry)}>{pipeline.app}</a>
                                        </th>
                                        <td>
                                            <Status {...summarize(pipeline)} />
                                        </td>
                                        <td>{pipeline.versions[0]?.label ?? 'nothing yet'}</td>
                                        <td>{running('staging')}</td>
                                        <td>{running('prod')}</td>
                                    </tr>
                                );
                            })}
                        </tbody>
                    </table>
                </div>
            )}
        </section>
    );
}

// Argo CD lets a user through to Kargo only by an Application of the project. Each team has one of its own,
// <team>-pipelines, so an app shows up here before its first promotion made an Application for it.
function entryOf(applications: Application[]): Application | undefined {
    return applications.find(app => app.metadata.name === `${app.spec.project}-pipelines`) ?? applications[0];
}

function PipelinesPage() {
    const [state, setState] = React.useState<{applications: Application[] | null; error: BridgeError | null}>({applications: null, error: null});
    const [attempt, setAttempt] = React.useState(0);
    React.useEffect(() => {
        let shown = true;
        const show = (result: typeof state) => {
            if (shown) {
                setState(result);
            }
        };
        listApplications().then(
            applications => {
                show({applications, error: null});
            },
            (error: unknown) => {
                show({applications: null, error: asBridgeError(error)});
            }
        );
        return () => {
            shown = false;
        };
    }, [attempt]);

    const projects = [...Map.groupBy(state.applications ?? [], app => app.spec.project).entries()].sort(([a], [b]) => a.localeCompare(b));
    return (
        <div className='kargo-ui'>
            <h2>Pipelines</h2>
            {state.error && <ErrorNotice error={state.error} retry={() => { setAttempt(attempt + 1); }} />}
            {!state.applications && !state.error && <Loading />}
            {state.applications && projects.length === 0 && <p className='kargo-ui__empty'>You are in no team, so there is no pipeline to show. Ask your team to add you to the catalog.</p>}
            {projects.map(([project, applications]) => {
                const entry = entryOf(applications);
                return entry && <TeamRows key={project} entry={entry} applications={applications} />;
            })}
        </div>
    );
}

function guarded<P extends object>(Component: React.ComponentType<P>): React.ComponentType<P> {
    return function Guarded(props: P) {
        return (
            <Boundary>
                <Component {...props} />
            </Boundary>
        );
    };
}

const style = document.createElement('style');
style.textContent = styles;
document.head.appendChild(style);

const Tab = guarded(PipelineTab);
window.extensionsAPI.registerAppViewExtension(Tab, TITLE, 'fa-route', app => app.spec.project !== 'default');
window.extensionsAPI.registerAppViewExtension(guarded(ObserveTab), OBSERVE_TITLE, OBSERVE_ICON, hasWorkload);
const GuardedResourceTab = guarded(ResourceTab);
OBSERVED.forEach(([group, kind]) => {
    window.extensionsAPI.registerResourceExtension(GuardedResourceTab, group, kind, OBSERVE_TITLE, {icon: `fa ${OBSERVE_ICON}`});
});
window.extensionsAPI.registerStatusPanelExtension(guarded(StatusItem), 'Promotion', 'kargo', Tab);
window.extensionsAPI.registerSystemLevelExtension(guarded(PipelinesPage), 'Pipelines', '/pipelines', 'fa-route');
