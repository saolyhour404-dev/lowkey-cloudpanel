-- Default direct access for deployed applications and live certificate checks.

-- Every successful replica deployment publishes the first replica on the node's
-- public interface with a random host port so the application is reachable at
-- http://<node public ip>:<public port> without configuring a domain.
ALTER TABLE applications ADD COLUMN IF NOT EXISTS public_port integer;
ALTER TABLE applications ADD COLUMN IF NOT EXISTS default_url text;

-- Result of the live TLS certificate verification (handshake against the domain
-- on port 443) that runs on demand and from the periodic verification job.
ALTER TABLE domains ADD COLUMN IF NOT EXISTS cert_verified boolean NOT NULL DEFAULT false;
ALTER TABLE domains ADD COLUMN IF NOT EXISTS cert_checked_at timestamptz;
ALTER TABLE domains ADD COLUMN IF NOT EXISTS cert_issuer text;

-- Live verification result stored on each certificate record (managed or
-- imported) so the SSL page shows whether the certificate is actually served
-- on the domain, who issued it and when it was last checked.
ALTER TABLE ssl_certificates ADD COLUMN IF NOT EXISTS verified boolean NOT NULL DEFAULT false;
ALTER TABLE ssl_certificates ADD COLUMN IF NOT EXISTS checked_at timestamptz;
ALTER TABLE ssl_certificates ADD COLUMN IF NOT EXISTS issuer text;
