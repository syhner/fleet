# Home Manager: installs fleet, and writes its config from settings, which
# take the same shape as config.toml (see the README).
self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.programs.fleet;
  toml = pkgs.formats.toml { };
in
{
  options.programs.fleet = {
    enable = lib.mkEnableOption "fleet, the machines on your tailnet";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "fleet.packages.\${system}.default";
      description = "The fleet package.";
    };

    settings = lib.mkOption {
      inherit (toml) type;
      default = { };
      example = lib.literalExpression ''
        {
          scope.tag = "tag:fleet";
          exclude = [ "*-rex" ];
          nix.flake = "~/dotfiles";
          probe = [
            {
              name = "failed";
              run = "systemctl --failed --no-legend | wc -l";
              match.os = "linux";
            }
          ];
        }
      '';
      description = "fleet's config.toml. Empty, there's no file, and fleet lists every peer.";
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];
    # fleet reads ~/.config on macOS too.
    xdg.configFile."fleet/config.toml" = lib.mkIf (cfg.settings != { }) {
      source = toml.generate "fleet-config.toml" cfg.settings;
    };
  };
}
