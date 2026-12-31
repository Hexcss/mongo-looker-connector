# Publishing MongoDB Reporting in the connector gallery

[Direct installations](looker-studio.md) can use a versioned Community Connector today. Google calls a public gallery listing a [Partner Connector](https://developers.google.com/data-studio/connector/publish-connector). Publishing this repository or a gateway release does not submit an application. Track gallery review separately from [v1.0 acceptance](roadmap/acceptance.md).

## Distribution decision

Use the [generic package](../connector/package.py) for review. It uses `PATH_KEY`, one external-request scope and an explicit HTTPS allowlist for registered reporting origins. The private IAM package is for installations with Google Cloud permissions. Keep the existing sandbox projects and customer deployments separate from the public review version.

A gallery user cannot enter an arbitrary new self-hosted URL in the current package. Decide how users obtain a registered origin and a scoped key. A supported hosted origin or a documented process to register installations can use the existing design. Adding an origin requires an updated deployment. Google has a review exception for variable endpoints. That exception alone would not change the connector's origin validation. Preserve credential isolation and validate the design before supporting other destinations.

## Submission checklist

Review [Google's requirements and submission form](https://developers.google.com/data-studio/connector/pscc-requirements) again before submitting.

- [ ] Choose a maintained, feature-complete production build. Publish setup, prerequisites, key issuance, access or sign-up instructions and support on a dedicated website. Host the terms of use and privacy policy on the same verified domain as the connector page. Explain stored user properties, gateway destinations, data handling and revocation. Assign a support owner.
- [ ] Update the packaged manifest. The [current manifest](../connector/appsscript.json) lacks `dataStudio.sources`, `privacyPolicyUrl` and `termsOfServiceUrl`. Include [`MONGODB`](https://github.com/googledatastudio/ds-data-registry/blob/master/sources/mongodb.json) and verify all other advertised sources against the registry. Point `addOnUrl` to the dedicated page. Verify the hosted support page. The current static logo is 40 × 40 pixels. Google recommends at least 48 × 48. Review the English copy and authentication and fee metadata.
- [ ] Associate the production script with an editable standard Google Cloud project. Verify domain ownership and [complete OAuth client verification](https://developers.google.com/apps-script/guides/client-verification) with all actual scopes, including external requests. Google requires this for gallery review even when the data credential is a reporting key. Test first consent with a fresh account and check for an unverified-app warning.
- [ ] Create a versioned Apps Script deployment named `Production`. Show the manifest in the editor. Verify the exact deployed version, configuration errors, invalid or expired credentials, field restrictions and a complete report using an isolated synthetic source. Include a shared template if the offered connector has a fixed schema. Our general connector discovers fields dynamically.
- [ ] With publisher authorization, give **viewer** access to the production script to `data-studio-contrib-qa@googlegroups.com` and `data-studio-contrib@google.com`. Review the gallery submitter terms, submit the Partner Connector form and track the decision. Keep private gateway secrets and real customer data out of review materials.
