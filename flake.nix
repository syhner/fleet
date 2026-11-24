{
  description = "fleet: the machines on your tailnet, with Rex and Nix";

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixos-26.05";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-darwin"
        "x86_64-linux"
      ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAll (pkgs: {
        default = pkgs.buildGoModule {
          pname = "fleet";
          version = self.shortRev or self.dirtyShortRev or "dev";
          src = self;
          vendorHash = "sha256-CVycV7wxo7nOHm7qjZKfJrIkNcIApUNzN1mSIIwQN0g=";
          env.CGO_ENABLED = 0;
          ldflags = [
            "-s"
            "-X main.version=${self.shortRev or self.dirtyShortRev or "dev"}"
          ];
          # the tests make git repositories
          nativeCheckInputs = [ pkgs.git ];
          meta = {
            description = "The machines on your tailnet, with Rex and Nix";
            mainProgram = "fleet";
          };
        };
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = [
            pkgs.go
            pkgs.gopls
          ];
          env.CGO_ENABLED = 0;
        };
      });

      checks = forAll (pkgs: {
        package = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      });

      formatter = forAll (pkgs: pkgs.nixfmt);

      homeManagerModules.default = import ./nix/home-manager.nix self;
    };
}
