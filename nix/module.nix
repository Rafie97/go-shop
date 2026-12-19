{ config, lib, pkgs, ... }:

let
  cfg = config.services.go-shop;
in
{
  options.services.go-shop = {
    enable = lib.mkEnableOption "Go Shop grocery store app";

    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.callPackage ./package.nix { };
      description = "Go Shop package to use";
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 8080;
      description = "Port for the HTTP server";
    };

    domain = lib.mkOption {
      type = lib.types.str;
      default = "shop.local";
      description = "Domain name for the shop";
    };

    database = {
      host = lib.mkOption {
        type = lib.types.str;
        default = "localhost";
        description = "PostgreSQL host";
      };

      port = lib.mkOption {
        type = lib.types.port;
        default = 5432;
        description = "PostgreSQL port";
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

      passwordFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = "Path to file containing database password";
      };

      createLocally = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Create PostgreSQL database locally";
      };
    };

    secretsFile = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      description = "Path to environment file with secrets (JWT_SECRET, etc)";
    };

    acme = {
      enable = lib.mkEnableOption "ACME/Let's Encrypt for HTTPS";

      email = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = "Email for Let's Encrypt notifications";
      };

      dnsProvider = lib.mkOption {
        type = lib.types.str;
        default = "cloudflare";
        description = "DNS provider for DNS-01 challenge";
      };

      credentialsFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = "Path to DNS provider API credentials";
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

  config = lib.mkIf cfg.enable {
    # Create user and group
    users.users.go-shop = {
      isSystemUser = true;
      group = "go-shop";
      home = "/var/lib/go-shop";
      createHome = true;
    };

    users.groups.go-shop = { };

    # PostgreSQL setup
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

    # Main service
    systemd.services.go-shop = {
      description = "Go Shop Server";
      after = [ "network.target" ] ++ lib.optional cfg.database.createLocally "postgresql.service";
      wants = lib.optional cfg.database.createLocally "postgresql.service";
      wantedBy = [ "multi-user.target" ];

      environment = {
        LISTEN_ADDR = "127.0.0.1:${toString cfg.port}";
        DATABASE_URL = "postgres://${cfg.database.user}@${cfg.database.host}:${toString cfg.database.port}/${cfg.database.name}?sslmode=disable";
        STATIC_DIR = "${cfg.package}/share/go-shop/static";
        ENV = "production";
        TRUSTED_PROXIES = "127.0.0.1/32,::1/128";
      };

      serviceConfig = {
        Type = "simple";
        User = "go-shop";
        Group = "go-shop";
        WorkingDirectory = "${cfg.package}/share/go-shop";
        ExecStart = "${cfg.package}/bin/server";
        Restart = "always";
        RestartSec = 5;

        # Security hardening
        NoNewPrivileges = true;
        PrivateTmp = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        ReadWritePaths = [ "/var/lib/go-shop" ];
        CapabilityBoundingSet = "";
        AmbientCapabilities = "";
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictNamespaces = true;
        LockPersonality = true;
        RestrictRealtime = true;
        RestrictSUIDSGID = true;
        RemoveIPC = true;
        PrivateMounts = true;
      } // lib.optionalAttrs (cfg.secretsFile != null) {
        EnvironmentFile = cfg.secretsFile;
      };
    };

    # ACME certificates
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
      recommendedOptimisation = true;
      recommendedGzipSettings = true;

      virtualHosts.${cfg.domain} = {
        forceSSL = cfg.acme.enable;
        enableACME = cfg.acme.enable && cfg.acme.credentialsFile == null;
        useACMEHost = lib.mkIf (cfg.acme.enable && cfg.acme.credentialsFile != null) cfg.domain;

        locations = {
          "/" = {
            proxyPass = "http://127.0.0.1:${toString cfg.port}";
            proxyWebsockets = true;
            extraConfig = ''
              proxy_read_timeout 300s;
              proxy_connect_timeout 75s;
            '';
          };

          "/static/" = {
            alias = "${cfg.package}/share/go-shop/static/";
            extraConfig = ''
              expires 1y;
              add_header Cache-Control "public, immutable";
              access_log off;
            '';
          };
        };
      };
    };

    # Firewall
    networking.firewall.allowedTCPPorts = lib.mkIf cfg.nginx.enable [
      80
      443
    ];
  };
}
