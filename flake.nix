{
  description = "Fleet: see what your NixOS hosts are running and what changed";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = {
    self,
    nixpkgs,
    ...
  }: let
    systems = ["x86_64-linux" "aarch64-linux"];
    forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
  in {
    packages = forAllSystems (pkgs: rec {
      ui = pkgs.buildNpmPackage {
        pname = "fleet-ui";
        version = "0.1.0";
        src = ./ui;
        npmDepsHash = "sha256-ye9tWIBJKf+BO43SX4mPqXBbkFuO88JyrpxIECo9R9g=";
        installPhase = "cp -r dist $out";
      };

      # The agent shells out to `nix path-info`, preferring the host's own nix
      # (it matches the daemon), and serves the UI built in.
      agent = pkgs.buildGoModule {
        pname = "fleet-agent";
        version = "0.1.0";
        src = ./.;
        subPackages = ["cmd/fleet-agent"];
        # stdlib only; switch to a real hash once go.sum exists
        vendorHash = null;
        nativeBuildInputs = [pkgs.makeWrapper];
        postInstall = ''
          wrapProgram $out/bin/fleet-agent \
            --suffix PATH : ${pkgs.lib.makeBinPath [pkgs.nix]} \
            --add-flags '-ui ${ui}'
        '';
        meta.mainProgram = "fleet-agent";
      };

      # Polls the agents and serves the same UI as a fleet overview.
      hub = pkgs.buildGoModule {
        pname = "fleet-hub";
        version = "0.1.0";
        src = ./.;
        subPackages = ["cmd/fleet-hub"];
        vendorHash = null;
        nativeBuildInputs = [pkgs.makeWrapper];
        postInstall = ''
          wrapProgram $out/bin/fleet-hub --add-flags '-ui ${ui}'
        '';
        meta.mainProgram = "fleet-hub";
      };
      # Matches package lists against the NVD CVE feeds; the hub runs it
      # (services.fleet-hub.cve).
      cve = pkgs.rustPlatform.buildRustPackage {
        pname = "fleet-cve";
        version = "0.1.0";
        src = ./cve;
        cargoLock.lockFile = ./cve/Cargo.lock;
        nativeBuildInputs = [pkgs.pkg-config];
        buildInputs = [pkgs.openssl];
        meta.mainProgram = "fleet-cve";
      };
      default = agent;
    });

    nixosModules.default = {
      imports = [(import ./nix/module.nix self) (import ./nix/hub.nix self)];
    };

    devShells = forAllSystems (pkgs: {
      default = pkgs.mkShell {
        packages = with pkgs; [go gopls nodejs jq cargo rustc rust-analyzer clippy rustfmt pkg-config];
        # fleet-cve's TLS (openssl-sys finds it through pkg-config)
        buildInputs = [pkgs.openssl];
      };
    });

    formatter = forAllSystems (pkgs: pkgs.alejandra);
  };
}
