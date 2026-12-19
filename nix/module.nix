{ config, lib, pkgs, ... }:

# NixOS module for Go Shop. flake.nix exports it as nixosModules.go-shop.
#
# Production model (see docs/DEPLOYMENT.md): the shop runs on a LAN host, is
# never reachable from the internet, and gets a real certificate with ACME
# DNS-01 (no inbound HTTP-01). nginx terminates TLS and proxies to the app on
# loopback; the app trusts X-Forwarded-* only from that local nginx.
let
  cfg = config.services.go-shop;
  inherit (lib) mkOption mkEnableOption types mkIf;

  listenAddress =
    if cfg.listenAddress != null then cfg.listenAddress
    else if cfg.nginx.enable then "127.0.0.1"
    else "0.0.0.0";

  # IPv6 literals need brackets in LISTEN_ADDR / proxy_pass.
  hostPort = addr: port:
    if lib.hasInfix ":" addr then "[${addr}]:${toString port}" else "${addr}:${toString port}";

  publicUrl =
    if cfg.publicUrl != null then cfg.publicUrl
    else if cfg.acme.enable then "https://${cfg.domain}"
    else null;

  upstreamHost = if listenAddress == "0.0.0.0" then "127.0.0.1"
    else if listenAddress == "::" then "::1"
    else listenAddress;

  # nginx connects from the address it dials; when the app listens on a LAN
  # address instead of loopback, that address must be trusted too.
  upstreamPrefix = if lib.hasInfix ":" upstreamHost then "${upstreamHost}/128" else "${upstreamHost}/32";
  trustedProxies =
    if cfg.trustedProxies != null then cfg.trustedProxies
    else if cfg.nginx.enable then
      lib.unique ([ "127.0.0.1/32" "::1/128" ] ++ lib.optional (!(lib.elem upstreamHost [ "127.0.0.1" "::1" ])) upstreamPrefix)
    else [ ];

  pgSetup = lib.optional (config.systemd.services ? postgresql-setup) "postgresql-setup.service";
in
{
  options.services.go-shop = {
    enable = mkEnableOption "Go Shop grocery store app";

    package = mkOption {
      type = types.package;
      default = pkgs.callPackage ./package.nix { };
      defaultText = lib.literalExpression "pkgs.callPackage ./package.nix { }";
      description = "Go Shop package to use.";
    };

    user = mkOption {
      type = types.str;
      default = "goshop";
      description = ''
        System user the service runs as. With a local database this must equal
        `database.user`, because PostgreSQL peer authentication maps the
        system user name to the database role.
      '';
    };

    listenAddress = mkOption {
      type = types.nullOr types.str;
      default = null;
      example = "0.0.0.0";
      description = ''
        Address the app listens on. `null` means 127.0.0.1 when nginx is
        enabled (nginx is the only way in) and 0.0.0.0 when it is not (the
        app itself serves the LAN, plain HTTP).
      '';
    };

    port = mkOption {
      type = types.port;
      default = 8080;
      description = "Port the app listens on.";
    };

    openFirewall = mkOption {
      type = types.bool;
      default = true;
      description = ''
        Open the LAN-facing ports: 80 and 443 when nginx is enabled, otherwise
        the app port. The shop must still never be port-forwarded to the
        internet.
      '';
    };

    domain = mkOption {
      type = types.str;
      default = "localhost";
      example = "shop.example.org";
      description = ''
        Host name customers use. With ACME this must be a real DNS name you
        control (resolving to the shop's LAN address, for example through the
        router's local DNS); the certificate is obtained with DNS-01.
      '';
    };

    publicUrl = mkOption {
      type = types.nullOr types.str;
      default = null;
      example = "https://shop.example.org";
      description = ''
        Canonical origin (PUBLIC_URL). `null` means `https://<domain>` when ACME
        is enabled and unset (plain HTTP development mode) otherwise.
      '';
    };

    trustedProxies = mkOption {
      type = types.nullOr (types.listOf types.str);
      default = null;
      description = ''
        TRUSTED_PROXIES. `null` means the local nginx (127.0.0.1/32, ::1/128)
        when nginx is enabled and nothing otherwise.
      '';
    };

    adminAllowedNetworks = mkOption {
      type = types.listOf types.str;
      default = [ ];
      example = [ "10.0.10.0/24" ];
      description = ''
        ADMIN_ALLOWED_NETWORKS: when non-empty, /admin and /setup return 404 to
        clients outside these networks. Only useful when staff devices and
        shopper Wi-Fi are on different networks.
      '';
    };

    environmentFile = mkOption {
      type = types.nullOr types.externalPath;
      default = null;
      example = "/run/secrets/go-shop.env";
      description = ''
        Optional systemd EnvironmentFile (outside the Nix store) for secrets,
        for example `DATABASE_URL=postgres://goshop:...@db.lan/goshop` when the
        database is remote. Values here override `databaseUrl`.
      '';
    };

    environment = mkOption {
      type = types.attrsOf types.str;
      default = { };
      example = { RATE_LIMIT_REVIEW_GUEST = "5"; };
      description = "Extra environment variables for the app (for example rate limits).";
    };

    databaseUrl = mkOption {
      type = types.str;
      default = "host=/run/postgresql dbname=${cfg.database.name} user=${cfg.database.user} sslmode=disable";
      defaultText = lib.literalExpression ''"host=/run/postgresql dbname=''${database.name} user=''${database.user} sslmode=disable"'';
      description = "PostgreSQL connection string (key=value form for the Unix socket).";
    };

    database = {
      createLocally = mkOption {
        type = types.bool;
        default = true;
        description = "Create the PostgreSQL database and role locally.";
      };

      name = mkOption {
        type = types.str;
        default = "goshop";
        description = "Database name (must equal `user` for ensureDBOwnership).";
      };

      user = mkOption {
        type = types.str;
        default = "goshop";
        description = "Database role.";
      };
    };

    acme = {
      enable = mkEnableOption ''
        a Let's Encrypt certificate for `domain` through ACME DNS-01. You must
        also set `security.acme.acceptTerms = true` yourself (that is your
        agreement with the CA), and `acme.email`'';

      email = mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Contact email for the ACME account.";
      };

      dnsProvider = mkOption {
        type = types.str;
        default = "cloudflare";
        description = ''
          lego DNS provider name (see https://go-acme.github.io/lego/dns/), for
          example `cloudflare`, `route53`, `porkbun`.
        '';
      };

      credentialsFile = mkOption {
        type = types.nullOr types.externalPath;
        default = null;
        example = "/run/secrets/go-shop-acme.env";
        description = ''
          Environment file with the DNS provider credentials lego needs, one
          `KEY=value` per line (for Cloudflare: `CF_DNS_API_TOKEN=...` with
          Zone:DNS:Edit on the zone). Keep it outside the Nix store (sops-nix,
          agenix, or a root-only file). Required when ACME is enabled.
        '';
      };
    };

    nginx.enable = mkOption {
      type = types.bool;
      default = true;
      description = "Put nginx in front of the app (needed for TLS).";
    };
  };

  config = mkIf cfg.enable {
    assertions = [
      {
        assertion = !cfg.acme.enable || cfg.nginx.enable;
        message = "services.go-shop.acme.enable needs services.go-shop.nginx.enable (nginx terminates TLS).";
      }
      {
        assertion = !cfg.acme.enable || cfg.acme.credentialsFile != null;
        message = "services.go-shop.acme.credentialsFile must be set: certificates are issued with DNS-01 only (the shop is not reachable from the internet).";
      }
      {
        assertion = !cfg.acme.enable || cfg.acme.email != null;
        message = "services.go-shop.acme.email must be set.";
      }
      {
        assertion = !cfg.acme.enable || (cfg.domain != "localhost" && lib.hasInfix "." cfg.domain);
        message = "services.go-shop.domain must be a real DNS name you control when ACME is enabled.";
      }
      {
        assertion = publicUrl == null || !(lib.hasPrefix "https://" publicUrl) || trustedProxies != [ ];
        message = "An https publicUrl needs trustedProxies (the app refuses to start otherwise).";
      }
      {
        assertion = !cfg.database.createLocally || cfg.user == cfg.database.user;
        message = "services.go-shop.user must equal services.go-shop.database.user for local peer authentication.";
      }
    ];

    users.users.${cfg.user} = {
      isSystemUser = true;
      group = cfg.user;
    };
    users.groups.${cfg.user} = { };

    services.postgresql = mkIf cfg.database.createLocally {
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
      # postgresql-setup.service (current nixpkgs) creates the role and
      # database; wait for it so the first boot does not race it.
      after = [ "network.target" ] ++ lib.optionals cfg.database.createLocally ([ "postgresql.service" ] ++ pgSetup);
      requires = lib.optionals cfg.database.createLocally ([ "postgresql.service" ] ++ pgSetup);
      wantedBy = [ "multi-user.target" ];

      environment = {
        LISTEN_ADDR = hostPort listenAddress cfg.port;
        DATABASE_URL = cfg.databaseUrl;
        STATIC_DIR = "${cfg.package}/share/go-shop/static";
        TRUSTED_PROXIES = lib.concatStringsSep "," trustedProxies;
        ADMIN_ALLOWED_NETWORKS = lib.concatStringsSep "," cfg.adminAllowedNetworks;
      } // lib.optionalAttrs (publicUrl != null) {
        PUBLIC_URL = publicUrl;
      } // cfg.environment;

      serviceConfig = {
        Type = "simple";
        User = cfg.user;
        Group = cfg.user;
        WorkingDirectory = "${cfg.package}/share/go-shop";
        ExecStart = lib.getExe cfg.package;
        EnvironmentFile = lib.mkIf (cfg.environmentFile != null) cfg.environmentFile;
        Restart = "always";
        RestartSec = 5;

        # Hardening. The app keeps no files: all state is in PostgreSQL.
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
        CapabilityBoundingSet = "";
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
      };
    };

    # Certificate through DNS-01 only. acceptTerms is deliberately not set
    # here: the machine's owner sets security.acme.acceptTerms themselves.
    security.acme = mkIf cfg.acme.enable {
      certs.${cfg.domain} = {
        email = cfg.acme.email;
        dnsProvider = cfg.acme.dnsProvider;
        # Ask a public resolver for the propagation check: with split DNS on
        # the router the local answer for the domain would mislead lego.
        dnsResolver = lib.mkDefault "1.1.1.1:53";
        environmentFile = cfg.acme.credentialsFile;
        group = config.services.nginx.group;
      };
    };

    services.nginx = mkIf cfg.nginx.enable {
      enable = true;
      recommendedProxySettings = true; # sends X-Forwarded-For / -Proto
      recommendedTlsSettings = true;
      recommendedGzipSettings = true;

      virtualHosts.${cfg.domain} = {
        forceSSL = cfg.acme.enable;
        useACMEHost = mkIf cfg.acme.enable cfg.domain;

        locations."/" = {
          proxyPass = "http://${hostPort upstreamHost cfg.port}";
          extraConfig = ''
            client_max_body_size 1m;
          '';
        };

        # Static files straight from the package. Names are not hashed, so
        # they must revalidate (no long-lived or immutable caching), and they
        # keep the headers the app would send.
        locations."/static/" = {
          root = "${cfg.package}/share/go-shop";
          tryFiles = "$uri =404";
          # Nix store files all have mtime 1, so Last-Modified/ETag would only
          # change with the file size: a same-size update would get a 304.
          # Always send the file (the LAN makes that cheap).
          extraConfig = ''
            etag off;
            if_modified_since off;
            add_header Cache-Control "no-cache" always;
            add_header X-Content-Type-Options "nosniff" always;
          '';
        };
      };
    };

    networking.firewall.allowedTCPPorts = mkIf cfg.openFirewall
      (if cfg.nginx.enable then [ 80 443 ] else [ cfg.port ]);
  };
}
