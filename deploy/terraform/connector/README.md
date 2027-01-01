# Google Cloud project for the gallery connector

Use this root once per publisher, independently of the gateway, website and review hostname. It creates a [standard Google Cloud project](https://developers.google.com/apps-script/guides/cloud-platform-projects) for **MongoDB Reporting** and enables the Apps Script API there. It leaves billing unlinked. It creates no OAuth secrets, IAM grants, shared links or public deployments.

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

## Connect Apps Script

1. In Google Auth Platform, check the selected project and publisher account. Configure the [reviewed branding and data access](../../../docs/connector-review.md#google-oauth-verification). For a new installation, start with **External** and **Testing**. Leave an existing production audience in place. The publisher must approve Google's user data policy.
2. Use a new Apps Script project for the gallery. Enable manifest visibility, copy the three reviewed files and verify them after reloading. In Project settings, use the number printed above. Switching projects revokes previous authorizations and Google does not allow switching back to a managed default project. Keep the existing sandbox projects unchanged.
3. Use a versioned test deployment. Add the designated test address to the OAuth test audience. [Unpublished connectors require read access](https://developers.google.com/data-studio/connector/share) to the script. With authorization, give the tester Viewer access only and keep general access restricted. Test accounts need no Cloud IAM role.
4. Follow the [review checklist](../../../docs/connector-review.md#publisher-actions). The external audience change, brand verification, brand publication, data access review and gallery listing each have separate controls. A clean Terraform plan verifies just the project and API.
