// The smallest stand-in for Argo CD's page: its React, its extensionsAPI and its theme class.
import * as React from 'react';
import {createRoot} from 'react-dom/client';

type Component = React.ComponentType<{application: object; openFlyout: () => void}>;

const application = {metadata: {name: 'shop-staging', namespace: 'argocd-system'}, spec: {project: 'team-a'}};
const root = document.createElement('div');
root.className = 'theme-light';
document.body.appendChild(root);
const mounted: React.ReactNode[] = [];
const mount = (Extension: Component) => {
    mounted.push(<Extension key={mounted.length} application={application} openFlyout={() => undefined} />);
};

Object.assign(window, {
    React,
    extensionsAPI: {
        registerAppViewExtension: mount,
        registerStatusPanelExtension: mount,
        registerSystemLevelExtension: () => undefined
    },
    showExtensions: () => {
        createRoot(root).render(mounted);
    }
});
