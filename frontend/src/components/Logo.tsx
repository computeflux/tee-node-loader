import type React from "react";

interface LogoProps {
  className?: string;
}

/** Computeflux 应用图标（源自 dapp public/appicon-full.svg）：
 *  去掉黑色背景矩形，viewBox 收紧裁剪到图形实际范围（577×307），
 *  fill-current 继承侧栏前景色（深/浅色与全部 Slack palette 自适应）。 */
const Logo: React.FC<LogoProps> = ({ className }) => (
  <svg
    role="img"
    aria-label="Computeflux Minter logo"
    viewBox="306 443 577 307"
    className={className}
    xmlns="http://www.w3.org/2000/svg"
  >
    <g transform="translate(306 438)" fill="currentColor">
      <rect x="416" y="5" width="161" height="39" />
      <rect x="416" y="273" width="161" height="39" />
      <rect x="0" y="273" width="171" height="39" />
      <rect x="0" y="5" width="171" height="39" />
      <polygon
        transform="translate(293.042352, 158.272977) rotate(45) translate(-293.042352, -158.272977)"
        points="98.0423523 136.335477 488.042352 136.335477 488.042352 180.210477 98.0423523 180.210477"
      />
      <polygon
        transform="translate(293.066727, 158.272977) rotate(135) translate(-293.066727, -158.272977)"
        points="98.0667273 136.335477 488.066727 136.335477 488.066727 180.210477 98.0667273 180.210477"
      />
      <rect x="0" y="39" width="39" height="239" />
      <rect x="538" y="39" width="39" height="234" />
    </g>
  </svg>
);

export default Logo;