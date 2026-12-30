import * as React from 'react';
import {AdvisoryLink, ErrorNotice, Loading, Status, Time} from './parts';
import {ScannedImage, Secret, Vulnerabilities} from './types';
import {Target, useAnswer} from './use-answer';

const SEVERITIES = ['CRITICAL', 'HIGH', 'MEDIUM'];

// What Trivy finds in an image today that was clean when CI released it.
function foundText(image: ScannedImage, severity: string): string {
    if (image.scanned === 0) {
        return 'not known yet';
    }
    const all = image.found[severity] ?? 0;
    return all === 0 ? 'none' : `${all}, ${image.found[`${severity}-fixable`] ?? 0} with a fix`;
}

function Severity(props: {severity: string}) {
    return <span className={`kargo-ui__severity kargo-ui__severity--${props.severity.toLowerCase()}`}>{props.severity.toLowerCase()}</span>;
}

function FindingsTable(props: {found: Vulnerabilities}) {
    const [severities, setSeverities] = React.useState(['CRITICAL', 'HIGH']);
    const {images} = props.found;
    const listed = props.found.listed.filter(found => severities.includes(found.severity));
    const total = images.flatMap(image => severities.map(severity => image.found[severity] ?? 0)).reduce((sum, count) => sum + count, 0);
    // During a rollout two versions run, and each has its own.
    const several = images.length > 1;
    return (
        <>
            <fieldset className='kargo-ui__bar'>
                <legend className='kargo-ui__hidden'>Severities</legend>
                {SEVERITIES.map(severity => (
                    <label key={severity} className='kargo-ui__check'>
                        <input
                            type='checkbox'
                            checked={severities.includes(severity)}
                            onChange={event => {
                                setSeverities(event.target.checked ? [...severities, severity] : severities.filter(other => other !== severity));
                            }}
                        />{' '}
                        {severity.toLowerCase()}
                    </label>
                ))}
            </fieldset>
            {listed.length === 0 ? (
                <p className='kargo-ui__empty kargo-ui__muted'>None of these severities.</p>
            ) : (
                <div className='kargo-ui__lines' tabIndex={0} role='region' aria-label='List of vulnerabilities'>
                    <table className='kargo-ui__table' aria-label='Vulnerabilities by name'>
                        <thead>
                            <tr>
                                <th scope='col'>Severity</th>
                                <th scope='col'>Vulnerability</th>
                                <th scope='col'>Package</th>
                                <th scope='col'>Installed</th>
                                <th scope='col'>Fixed in</th>
                                <th scope='col'>What it is</th>
                                {several && <th scope='col'>Image</th>}
                            </tr>
                        </thead>
                        <tbody>
                            {listed.map(found => (
                                <tr key={`${found.image} ${found.id} ${found.package} ${found.installed}`}>
                                    <td>
                                        <Severity severity={found.severity} />
                                    </td>
                                    <td className='kargo-ui__nowrap'>
                                        <AdvisoryLink id={found.id} />
                                    </td>
                                    <td>{found.package}</td>
                                    <td className='kargo-ui__text'>{found.installed}</td>
                                    {found.fixed === '' ? <td className='kargo-ui__nowrap'>no fix yet</td> : <td className='kargo-ui__text'>{found.fixed}</td>}
                                    <td>{found.title}</td>
                                    {several && <td>{found.image}</td>}
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            {listed.length < total && (
                <p className='kargo-ui__muted'>
                    These are the {listed.length} most urgent of {total}. The counts above are complete.
                </p>
            )}
        </>
    );
}

function SecretsTable(props: {secrets: Secret[]}) {
    return (
        <table className='kargo-ui__table' aria-label='Secrets by file'>
            <thead>
                <tr>
                    <th scope='col'>Severity</th>
                    <th scope='col'>Looks like</th>
                    <th scope='col'>File</th>
                    <th scope='col'>Image</th>
                </tr>
            </thead>
            <tbody>
                {props.secrets.map(secret => (
                    <tr key={`${secret.image} ${secret.rule} ${secret.severity} ${secret.file}`}>
                        <td>
                            <Severity severity={secret.severity} />
                        </td>
                        <td>{secret.rule}</td>
                        <td className='kargo-ui__text'>{secret.file}</td>
                        <td>{secret.image}</td>
                    </tr>
                ))}
            </tbody>
        </table>
    );
}

function SecretsSection(props: {found: Vulnerabilities}) {
    const {images, secrets} = props.found;
    const total = images.reduce((sum, image) => sum + image.secrets, 0);
    return (
        <section className='kargo-ui__pipeline' aria-label='Secrets in the image'>
            <h3>Secrets in the image</h3>
            {total === 0 ? (
                images.every(image => image.scanned === 0) ? (
                    <p className='kargo-ui__muted'>Not known yet.</p>
                ) : (
                    <Status tone='good' text='Nothing in the scanned images looks like a secret.' />
                )
            ) : (
                <>
                    <p>
                        Whoever can fetch the image can read these. Make a new secret, take the old one out of the image, and release. What was found is
                        shown nowhere.
                    </p>
                    <SecretsTable secrets={secrets} />
                    {secrets.length < total && (
                        <p className='kargo-ui__muted'>
                            These are {secrets.length} of {total}.
                        </p>
                    )}
                </>
            )}
        </section>
    );
}

export function VulnerabilitiesSection(props: {target: Target; round: number}) {
    const {value, error, reload} = useAnswer<Vulnerabilities>(props.target, 'vulnerabilities', {}, props.round);
    return (
        <>
            <section className='kargo-ui__pipeline' aria-label='Vulnerabilities'>
                <h3>Vulnerabilities</h3>
                {error && <ErrorNotice error={error} retry={reload} />}
                {!value && !error && <Loading />}
                {value?.images.length === 0 && <p className='kargo-ui__empty kargo-ui__muted'>The images that run are not scanned yet.</p>}
                {value && value.images.length > 0 && (
                    <table className='kargo-ui__table'>
                        <thead>
                            <tr>
                                <th scope='col'>Image that runs</th>
                                <th scope='col'>Critical</th>
                                <th scope='col'>High</th>
                                <th scope='col'>Medium</th>
                                <th scope='col'>Scanned</th>
                            </tr>
                        </thead>
                        <tbody>
                            {value.images.map(image => (
                                <tr key={image.image}>
                                    <th scope='row'>{image.image}</th>
                                    <td>
                                        <Status tone={image.found['CRITICAL-fixable'] ? 'bad' : 'idle'} text={foundText(image, 'CRITICAL')} />
                                    </td>
                                    <td>{foundText(image, 'HIGH')}</td>
                                    <td>{foundText(image, 'MEDIUM')}</td>
                                    <td>{image.scanned === 0 ? 'not yet: a new image takes some minutes' : <Time time={new Date(image.scanned * 1000).toISOString()} />}</td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                )}
                {value && value.listed.length > 0 && <FindingsTable found={value} />}
            </section>
            {value && value.images.length > 0 && <SecretsSection found={value} />}
        </>
    );
}
