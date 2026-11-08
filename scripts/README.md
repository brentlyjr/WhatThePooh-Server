# Scripts Directory

This directory contains scripts for deploying and managing the WhatThePooh Server.

## Scripts Overview

### Local Development
- **`run-local.sh`**: Local development script that sets up environment variables and starts the server with sandbox APNS
- **`export-feedback.go`**: Exports a `user_feedback.logs` blob as pretty JSON. `--db prod` reads `scripts/gcp_config.sh`; `--db test` reads `scripts/local_config.sh`. Run from the repo root:

  ```bash
  go run ./scripts/export-feedback.go --db prod --list
  go run ./scripts/export-feedback.go --db prod --id 128
  ```

  `--list` prints each row’s id, date, name, logs size, and a short feedback snippet. `--id` writes `YYYY-MM-DD.json` in the current directory (or `YYYY-MM-DD-<id>.json` if that date file already exists). It also writes one `.txt` per day of console logs next to that file, named `YYYY-MM-DD-<log day>.txt`, with the JSON filename’s stem so the text files stay paired with that export.

### Google Cloud Platform (GCP) Deployment
- **`gcp-deploy.sh`**: Main deployment script for GCP Cloud Run
- **`gcp-destroy.sh`**: Cleanup script to remove GCP resources
- **`gcp-logs.sh`**: Script to view GCP logs
- **`gcs-deploy.sh`**: Syncs the `static_assets/` directory to a public GCS bucket for iOS client consumption
- **`gcp_config.sh`**: Configuration file for GCP deployment (contains secrets)

## Quick Start

### Local Development
```bash
./scripts/run-local.sh
```

### GCP Deployment
```bash
cd scripts
./gcp-deploy.sh
```

### Static Asset Deployment (GCS)
```bash
./scripts/gcs-deploy.sh
```
Uploads the contents of `static_assets/` (in the repo root) to the public GCS bucket defined by `STATIC_BUCKET_NAME` in `gcp_config.sh`. The bucket is created on first run with uniform bucket-level access and `allUsers` granted Storage Object Viewer. `.json` files are stored gzipped (served with `Content-Encoding: gzip`), and `manifest.json` is published with `Cache-Control: no-cache, max-age=0` so iOS clients always fetch a fresh copy on launch.

After a successful run, files are reachable at:
```
https://storage.googleapis.com/<STATIC_BUCKET_NAME>/<filename>
```

## Prerequisites

1.  **Google Cloud SDK (`gcloud`)**: Install the SDK from [here](https://cloud.google.com/sdk/docs/install).
2.  **A GCP Project**: You need an active GCP project with billing enabled.
3.  **Authentication**: You must be authenticated with GCP. Run `gcloud auth login` and `gcloud auth application-default login`.
4.  **APNS Key**: Your Apple Push Notification service key (`.p8` file) must be in the parent `keys/` directory.

## Setup

### 1. Configure GCP Project Settings

First, ensure your local `gcloud` CLI is pointing to the correct project:

```bash
gcloud config set project YOUR-PROJECT-ID
```

### 2. Configure Deployment Settings

The deployment script uses a configuration file for all your secrets and application settings.

*   **Copy the example config:**
    ```bash
    cp gcp_config.sh.example gcp_config.sh
    ```

*   **Edit `gcp_config.sh`:**
    Open the newly created `gcp_config.sh` file and replace all placeholder values (e.g., `"your-apns-key-id"`) with your actual credentials and settings. The script will use these values to configure secrets in Secret Manager.

### 3. Make the Script Executable

You only need to do this once.

```bash
chmod +x gcp-deploy.sh
```

## Deployment

To deploy the application, simply run the main deployment script from the **scripts directory**:

```bash
./gcp-deploy.sh
```

This single script handles the entire deployment pipeline:

1.  **Enables APIs**: Activates Cloud Run, Artifact Registry, Cloud Build, and Secret Manager.
2.  **Manages Secrets**: Creates or updates secrets in Google Secret Manager using the values from `gcp_config.sh`.
3.  **Grants Permissions**: Ensures the Cloud Run service has permission to access the necessary secrets.
4.  **Creates Registry**: Creates a new Artifact Registry repository if one doesn't already exist.
5.  **Builds & Pushes Image**: Uses Cloud Build to build the Docker image and push it to your Artifact Registry.
6.  **Deploys to Cloud Run**: Deploys the new container image to Cloud Run, applying all environment variables and mounting the secrets.

At the end of the script, it will print the stable **Service URL** for your application.

## Monitoring

### View Logs in the Console

The easiest way to view logs is in the Google Cloud Console.

1.  Go to the [Cloud Run](https://console.cloud.google.com/run) section of the console.
2.  Click on your `what-the-pooh-server` service.
3.  Navigate to the **LOGS** tab.

### View Logs with `gcloud`

You can also tail logs from your terminal using the `gcloud` CLI.

```bash
gcloud run services logs tail what-the-pooh-server --project YOUR-PROJECT-ID --region us-west1
```

## How It Works

*   **`gcp-deploy.sh`**: This is the all-in-one script that orchestrates the entire deployment. It is designed to be idempotent, meaning you can run it repeatedly without causing errors. It will simply update existing resources.
*   **`gcp_config.sh`**: This file contains your secrets and configuration. **It is ignored by Git and should never be committed to source control.**
*   **Secret Manager**: All sensitive values (API keys, etc.) are stored securely in Google Secret Manager, not in environment variables directly. The Cloud Run service is granted secure access to these secrets at runtime.
*   **Cloud Build**: Builds are performed server-side by Cloud Build, which is faster and more consistent than building on a local machine.
*   **Cloud Run**: The serverless platform that runs your container, automatically handling scaling (with a minimum of 1 instance as currently configured). 