Deliberately without a manifest. Every team has an Application `<team>-pipelines` on this directory
(`charts/team/templates/pipelines.yaml`): it deploys nothing, and through it the team sees the pipelines of all its
apps in Argo CD, also of an app that was never promoted and so has no Application.
