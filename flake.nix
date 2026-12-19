{
  description = "Go Shop - Self-hosted grocery store shopping app";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    (flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};

        # Go shop server
        go-shop = pkgs.buildGoModule {
          pname = "go-shop";
          version = "0.1.0";

          src = ./.;

          vendorHash = null; # Will be set after first build

          nativeBuildInputs = [ pkgs.templ ];

          preBuild = ''
            # Generate templ files
            templ generate
          '';

          subPackages = [ "cmd/server" ];

          postInstall = ''
            mkdir -p $out/share/go-shop
            cp -r static $out/share/go-shop/
            cp -r db $out/share/go-shop/
          '';

          meta = with pkgs.lib; {
            description = "Self-hosted grocery store shopping assistant";
            homepage = "https://github.com/rafa/go-shop";
            license = licenses.mit;
            maintainers = [ ];
          };
        };
      in
      {
        packages = {
          default = go-shop;
          go-shop = go-shop;
        };

        devShells.default = pkgs.mkShell {
          buildInputs = with pkgs; [
            # Go tooling
            go
            gopls
            gotools
            go-tools
            delve

            # Templ for HTML templates
            templ

            # Database (for local dev only - NixOS module uses system PostgreSQL)
            postgresql

            # Development tools
            air # Hot reload
            sqlc # SQL code generation

            # Utilities
            curl
            jq
          ];

          shellHook = ''
            echo "Go Shop development environment"
            echo ""
            echo "Commands:"
            echo "  make dev     - Start development server with hot reload"
            echo "  make build   - Build production binary"
            echo "  make test    - Run tests"
            echo "  make generate - Generate templ and sqlc code"
            echo ""
          '';
        };
      })) // {
      # NixOS module (system-independent, at top level)
      nixosModules.go-shop = { config, lib, pkgs, ... }:
        let
          cfg = config.services.go-shop;
        in
        {
          options.services.go-shop = {
            enable = lib.mkEnableOption "Go Shop service";

            package = lib.mkOption {
              type = lib.types.package;
              default = self.packages.${pkgs.system}.go-shop;
              description = "Go Shop package to use";
            };

            port = lib.mkOption {
              type = lib.types.port;
              default = 8080;
              description = "Port to listen on";
            };

            domain = lib.mkOption {
              type = lib.types.str;
              default = "localhost";
              description = "Domain name for the service";
            };

            databaseUrl = lib.mkOption {
              type = lib.types.str;
              default = "host=/run/postgresql dbname=goshop user=goshop sslmode=disable";
              description = "PostgreSQL connection string (key=value format for Unix sockets)";
            };

            sessionSecretFile = lib.mkOption {
              type = lib.types.nullOr lib.types.path;
              default = null;
              description = ''
                Path to file containing session secret for authentication.
                If null and autoGenerateSessionSecret is true, a secret will be auto-generated.
                For SOPS: config.sops.secrets."go-shop/session-secret".path
              '';
            };

            autoGenerateSessionSecret = lib.mkOption {
              type = lib.types.bool;
              default = true;
              description = ''
                Automatically generate a session secret if sessionSecretFile is not specified.
                The secret is stored persistently in /var/lib/go-shop/session.key.
                Set to false if you want to manage secrets with SOPS/agenix.
              '';
            };

            storage = {
              dataDir = lib.mkOption {
                type = lib.types.path;
                default = "/var/lib/go-shop";
                description = "Data directory for persistent storage";
              };
            };

            database = {
              createLocally = lib.mkOption {
                type = lib.types.bool;
                default = true;
                description = "Create the PostgreSQL database locally";
              };

              name = lib.mkOption {
                type = lib.types.str;
                default = "goshop";
                description = "Database name";
              };

              user = lib.mkOption {
                type = lib.types.str;
                default = "goshop";
                description = "Database user";
              };
            };

            acme = {
              enable = lib.mkEnableOption "ACME/Let's Encrypt";

              email = lib.mkOption {
                type = lib.types.str;
                default = "";
                description = "Email for ACME notifications";
              };

              dnsProvider = lib.mkOption {
                type = lib.types.str;
                default = "cloudflare";
                description = "DNS provider for DNS-01 challenge";
              };

              credentialsFile = lib.mkOption {
                type = lib.types.nullOr lib.types.path;
                default = null;
                description = "Path to DNS provider credentials";
              };
            };

            nginx = {
              enable = lib.mkOption {
                type = lib.types.bool;
                default = true;
                description = "Enable nginx reverse proxy";
              };
            };
          };

          config = lib.mkIf cfg.enable (let
            # Determine secret path: user-provided or auto-generated
            sessionSecretPath = if cfg.sessionSecretFile != null
              then cfg.sessionSecretFile
              else "${cfg.storage.dataDir}/session.key";
          in {
            users.users.go-shop = {
              isSystemUser = true;
              group = "go-shop";
              home = cfg.storage.dataDir;
              createHome = true;
            };

            users.groups.go-shop = { };

            # Create data directory with proper permissions
            systemd.tmpfiles.rules = [
              "d ${cfg.storage.dataDir} 0750 go-shop go-shop -"
            ];

            # PostgreSQL database
            services.postgresql = lib.mkIf cfg.database.createLocally {
              enable = true;
              ensureDatabases = [ cfg.database.name ];
              ensureUsers = [
                {
                  name = cfg.database.user;
                  ensureDBOwnership = true;
                }
              ];
            };

            systemd.services.go-shop = {
              description = "Go Shop Server";
              after = [ "network.target" ] ++ lib.optional cfg.database.createLocally "postgresql.service";
              wants = lib.optional cfg.database.createLocally "postgresql.service";
              wantedBy = [ "multi-user.target" ];

              environment = {
                LISTEN_ADDR = "127.0.0.1:${toString cfg.port}";
                DATABASE_URL = cfg.databaseUrl;
                STATIC_DIR = "${cfg.package}/share/go-shop/static";
                DATA_DIR = cfg.storage.dataDir;
                ENV = "production";
                # The local nginx reverse proxy is the only trusted source of
                # X-Forwarded-* headers (and of the real client IP).
                TRUSTED_PROXIES = "127.0.0.1/32,::1/128";
              };

              serviceConfig = {
                Type = "simple";
                User = "go-shop";
                Group = "go-shop";
                WorkingDirectory = "${cfg.package}/share/go-shop";
                Restart = "always";
                RestartSec = 5;

                # Hardening
                NoNewPrivileges = true;
                PrivateTmp = true;
                ProtectSystem = "strict";
                ProtectHome = true;
                PrivateDevices = true;
                ProtectKernelTunables = true;
                ProtectKernelModules = true;
                ProtectControlGroups = true;
                RestrictSUIDSGID = true;
                RestrictNamespaces = true;
                LockPersonality = true;
                RemoveIPC = true;
                ReadWritePaths = [ cfg.storage.dataDir ];
              };

              # Generate session secret if needed, then start the server
              script = ''
                # Auto-generate session secret if it doesn't exist
                if [ ! -f "${sessionSecretPath}" ] && [ "${lib.boolToString cfg.autoGenerateSessionSecret}" = "true" ]; then
                  echo "Generating session secret..."
                  ${pkgs.openssl}/bin/openssl rand -base64 48 > "${sessionSecretPath}"
                  chmod 600 "${sessionSecretPath}"
                fi

                export SESSION_SECRET="$(cat ${sessionSecretPath})"
                exec ${cfg.package}/bin/server
              '';
            };

            # ACME/Let's Encrypt
            security.acme = lib.mkIf cfg.acme.enable {
              acceptTerms = true;
              defaults.email = cfg.acme.email;
              certs.${cfg.domain} = lib.mkIf (cfg.acme.credentialsFile != null) {
                dnsProvider = cfg.acme.dnsProvider;
                credentialsFile = cfg.acme.credentialsFile;
              };
            };

            # Nginx reverse proxy
            services.nginx = lib.mkIf cfg.nginx.enable {
              enable = true;
              recommendedProxySettings = true;
              recommendedTlsSettings = true;
              recommendedGzipSettings = true;

              virtualHosts.${cfg.domain} = {
                forceSSL = cfg.acme.enable;
                enableACME = cfg.acme.enable && cfg.acme.credentialsFile == null;
                useACMEHost = lib.mkIf (cfg.acme.enable && cfg.acme.credentialsFile != null) cfg.domain;

                locations."/" = {
                  proxyPass = "http://127.0.0.1:${toString cfg.port}";
                  proxyWebsockets = true;
                };

                locations."/static/" = {
                  root = "${cfg.package}/share/go-shop";
                  tryFiles = "$uri $uri/ =404";
                  extraConfig = ''
                    expires 1y;
                    add_header Cache-Control "public, immutable";
                  '';
                };
              };
            };

            # Firewall
            networking.firewall.allowedTCPPorts = lib.mkIf cfg.nginx.enable [ 80 443 ];
          });
        };

      nixosModules.default = self.nixosModules.go-shop;
    };
}
