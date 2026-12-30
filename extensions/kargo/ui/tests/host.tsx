// The smallest stand-in for Argo CD's page: its React, its extensionsAPI and its theme class.
import * as React from 'react';
import {createRoot} from 'react-dom/client';

type Component = React.ComponentType<{application: object; resource: object; openFlyout: () => void}>;

const application = {metadata: {name: 'shop-staging', namespace: 'argocd-system'}, spec: {project: 'team-a'}};
const root = document.createElement('div');
root.className = 'theme-light';
document.body.appendChild(root);
const mounted: {view: string; node: React.ReactNode}[] = [];
const mount = (Extension: Component, view: string, resource: object) => {
    mounted.push({view, node: <Extension key={mounted.length} application={application} resource={resource} openFlyout={() => undefined} />});
};

Object.assign(window, {
    React,
    extensionsAPI: {
        registerAppViewExtension: (Extension: Component, title: string) => {
            mount(Extension, title, {});
        },
        // The tab of a resource is shown as `<title> of <kind>`.
        registerResourceExtension: (Extension: Component, _group: string, kind: string, title: string) => {
            mount(Extension, `${title} of ${kind}`, {kind, metadata: {name: 'shop-6d5c'}});
        },
        registerStatusPanelExtension: (Extension: Component) => {
            mount(Extension, 'Pipeline', {});
        },
        registerSystemLevelExtension: () => undefined
    },
    showExtensions: (view: string) => {
        createRoot(root).render(mounted.filter(extension => extension.view === view).map(extension => extension.node));
    }
});
