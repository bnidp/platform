import * as React from 'react';
import {valueText} from './chart';
import {runbookUrl} from './model';
import {ErrorNotice, Loading, NewTabLink, Status} from './parts';
import {Alert, Quota, TeamOverview} from './types';
import {Target, useAnswer} from './use-answer';

// The resources of the quota that charts/team sets.
const RESOURCES: Partial<Record<string, {title: string; unit: string}>> = {
    'limits.ephemeral-storage': {title: 'Scratch space, limits', unit: 'bytes'},
    'limits.memory': {title: 'Memory, limits', unit: 'bytes'},
    persistentvolumeclaims: {title: 'Volumes', unit: 'count'},
    pods: {title: 'Pods', unit: 'count'},
    'requests.cpu': {title: 'CPU, requests', unit: 'cores'},
    'requests.memory': {title: 'Memory, requests', unit: 'bytes'},
    'requests.storage': {title: 'Volumes, size', unit: 'bytes'}
};
// From here on a new pod may not fit any more.
const TIGHT = 90;

function QuotaRow(props: {quota: Quota}) {
    const {resource, used, hard} = props.quota;
    const {title, unit} = RESOURCES[resource] ?? {title: resource, unit: 'count'};
    const share = hard === 0 ? 100 : (used / hard) * 100;
    const tight = share >= TIGHT;
    return (
        <tr>
            <th scope='row'>{title}</th>
            <td className='kargo-ui__quota'>
                <div className='kargo-ui__track' aria-hidden='true'>
                    <div className={`kargo-ui__fill${tight ? ' kargo-ui__fill--tight' : ''}`} style={{width: `${Math.min(100, share)}%`}} />
                </div>
            </td>
            <td className='kargo-ui__nowrap'>
                {valueText(unit, used)} of {valueText(unit, hard)}
            </td>
            <td className='kargo-ui__nowrap'>{tight ? <Status tone='bad' text={`${share.toFixed(0)} %, nearly used up`} /> : `${share.toFixed(0)} %`}</td>
        </tr>
    );
}

function AlertRow(props: {alert: Alert}) {
    const {alert} = props;
    return (
        <tr>
            <td>
                <Status tone={alert.state === 'firing' ? 'bad' : 'wait'} text={alert.state} />
            </td>
            <th scope='row'>
                <NewTabLink url={runbookUrl(alert.name)} site='the runbook'>
                    {alert.name}
                </NewTabLink>
            </th>
            <td>{alert.severity}</td>
            <td>{alert.env}</td>
            <td className='kargo-ui__text'>{alert.object}</td>
        </tr>
    );
}

export function TeamSection(props: {target: Target; round: number}) {
    const {value, error, reload} = useAnswer<TeamOverview>(props.target, 'overview', {}, props.round);
    if (error) {
        return <ErrorNotice error={error} retry={reload} />;
    }
    if (!value) {
        return <Loading />;
    }
    return (
        <>
            <section className='kargo-ui__pipeline' aria-label='Alerts'>
                <h3>Alerts of team {value.team}</h3>
                {value.alerts.length === 0 ? (
                    <Status tone='good' text='Nothing is firing or pending, in any environment.' />
                ) : (
                    <div className='kargo-ui__scroll'>
                        <table className='kargo-ui__table'>
                            <thead>
                                <tr>
                                    <th scope='col'>State</th>
                                    <th scope='col'>Alert, and what to do</th>
                                    <th scope='col'>Severity</th>
                                    <th scope='col'>Environment</th>
                                    <th scope='col'>About</th>
                                </tr>
                            </thead>
                            <tbody>
                                {value.alerts.map((alert, index) => (
                                    <AlertRow key={index} alert={alert} />
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
                {value.alertCount > value.alerts.length && (
                    <p className='kargo-ui__muted'>
                        These are {value.alerts.length} of {value.alertCount}. Grafana has the others.
                    </p>
                )}
            </section>
            <section className='kargo-ui__pipeline' aria-label='Quota'>
                <h3>
                    Quota of team {value.team} in {value.env}
                </h3>
                {value.quotas.length === 0 ? (
                    <p className='kargo-ui__empty kargo-ui__muted'>No quota is known.</p>
                ) : (
                    <table className='kargo-ui__table'>
                        <thead>
                            <tr>
                                <th scope='col'>For all apps together</th>
                                <th scope='col'>Used</th>
                                <th scope='col' />
                                <th scope='col' />
                            </tr>
                        </thead>
                        <tbody>
                            {value.quotas.map(quota => (
                                <QuotaRow key={quota.resource} quota={quota} />
                            ))}
                        </tbody>
                    </table>
                )}
            </section>
        </>
    );
}
