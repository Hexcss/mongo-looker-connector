# Google Cloud project for the gallery connector

Use this root once per publisher, independently of the gateway, website and review hostname. It creates a [standard Google Cloud project](https://developers.google.com/apps-script/guides/cloud-platform-projects) for **MongoDB Reporting** and enables the Apps Script API there. It leaves billing unlinked. By default it adds no IAM grants. It creates no OAuth secrets, shared links or public deployments.

## Provision the project

Use the publisher account with project creation rights and access to the existing private state bucket. Set `PROJECT_ID` to the project hosting that bucket and choose a new globally unique `TF_VAR_connector_project_id`. Keep both values stable on future runs. The GCS state prefix is `publisher/connector`.

```sh
export PROJECT_ID=example-publisher OPERATOR_ACCOUNT=operator@example.org
export TF_VAR_connector_project_id=example-reporting-connector
tf=deploy/terraform/with-account
root=deploy/terraform/connector
umask 077
work=$(mktemp -d)
"$tf" -chdir="$root" init -input=false -lockfile=readonly -backend-config="bucket=$PROJECT_ID-tfstate"
"$tf" -chdir="$root" validate
"$tf" -chdir="$root" test -test-directory=plan-tests
"$tf" -chdir="$root" plan -out="$work/connector.tfplan"
```

On the first run expect two additions and no changes or deletions. Review the target project and service. Stop if the project already exists outside this state or the plan would replace an existing identity. The project is protected against destruction.

```sh
"$tf" -chdir="$root" apply "$work/connector.tfplan"
"$tf" -chdir="$root" plan -detailed-exitcode
"$tf" -chdir="$root" output -raw project_number
```

## Delegate project access management

For an existing connector, keep the same backend, project IDs and workspace. To let another Google Account manage project access, supply `project_iam_admins` in a private, ignored `access.auto.tfvars.json` in this directory. Use stable labels that reveal no personal information.

```json
{
  "project_iam_admins": {
    "secondary": "admin@example.org"
  }
}
```

The [Project IAM Admin role](https://cloud.google.com/resource-manager/docs/access-control-proj) can grant and revoke project access, including privileged roles. Assign it only to trusted administrators. Each entry manages one membership on the connector project. Other members, project ownership, the publisher's infrastructure, OAuth branding and script deployments are untouched. Script access and OAuth configuration permissions are separate.

Use the plan, apply and repeat-plan steps above. For one additional account, expect one `google_project_iam_member.admin` creation and zero changes or deletions. Protect the state, inputs and saved plans. Supply the same complete map on every run, including from other checkouts. Omitting a previously managed entry plans removal of its grant. To revoke access, remove that entry and review the removal before applying.

## Connect Apps Script

1. In Google Auth Platform, check the selected project and publisher account. Configure the [reviewed branding and data access](../../../docs/connector-review.md#google-oauth-verification). For a new installation, start with **External** and **Testing**. Leave an existing production audience in place. The publisher must approve Google's user data policy.
2. Use a new Apps Script project for the gallery. Enable manifest visibility, copy the three reviewed files and verify them after reloading. In Project settings, use the number printed above. Switching projects revokes previous authorizations and Google does not allow switching back to a managed default project. Keep the existing sandbox projects unchanged.
3. Use a versioned test deployment. Add the designated test address to the OAuth test audience. [Unpublished connectors require read access](https://developers.google.com/data-studio/connector/share) to the script. With authorization, give the tester Viewer access only and keep general access restricted. Test accounts need no Cloud IAM role.
4. Follow the [review checklist](../../../docs/connector-review.md#publisher-actions). The external audience change, brand verification, brand publication, data access review and gallery listing each have separate controls. A clean Terraform plan covers the project, API and any configured IAM memberships.
